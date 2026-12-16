// WebSocket lifecycle for a chat session: connects to /ws/chat/{id},
// dispatches frames, and reconnects with backoff until closed or gone.
import { transport } from '../transport';
import type { ChatImage, ChatProtocol, ConversationRecord } from './types';

export type ChatSocketStatus = 'connecting' | 'connected' | 'disconnected' | 'gone';

interface ChatHistoryTiming {
  loadId?: string;
  startedAt: number;
  openedAt: number;
  receivedAt: number;
  parsedAt: number;
  frameChars: number;
}

// Resume metadata from a history frame. lastSeq is absent from older daemons
// (rolling reload), which always send full history.
export interface ChatHistoryMetadata {
  since?: number;
  lastSeq?: number;
  reset?: boolean;
  backfill?: boolean;
}

export interface ChatSocketHandlers {
  onHistory(
    protocol: ChatProtocol,
    records: ConversationRecord[],
    timing: ChatHistoryTiming,
    metadata: ChatHistoryMetadata
  ): void;
  onHistoryChunk?(records: ConversationRecord[], done: boolean): void;
  onRecord(record: ConversationRecord): void;
  onStatus(status: ChatSocketStatus): void;
  onError?(message: string): void;
}

const initialDelayMs = 500;
const maxDelayMs = 5000;

export class ChatSocket {
  private ws: WebSocket | null = null;
  private closedByUser = false;
  private delayMs = initialDelayMs;
  private reconnectTimer: ReturnType<typeof setTimeout> | null = null;

  // getSince is read on every (re)connect so each one resumes from the
  // caller's latest durable sequence; undefined requests full history.
  constructor(
    private sessionId: string,
    private handlers: ChatSocketHandlers,
    private getSince?: () => number | undefined
  ) {}

  connect(): void {
    this.closedByUser = false;
    this.open();
  }

  close(): void {
    this.closedByUser = true;
    if (this.reconnectTimer !== null) {
      clearTimeout(this.reconnectTimer);
      this.reconnectTimer = null;
    }
    this.ws?.close();
    this.ws = null;
  }

  /** True when an OPEN socket accepted the frame; not a daemon delivery acknowledgement. */
  send(text: string, images: ChatImage[]): boolean {
    return this.writeFrame({ type: 'send', text, images });
  }

  interrupt(): void {
    this.writeFrame({ type: 'interrupt' });
  }

  permission(
    requestId: string,
    allow: boolean,
    updatedInput?: Record<string, unknown>,
    message?: string
  ): void {
    this.writeFrame({
      type: 'permission',
      request_id: requestId,
      allow,
      ...(updatedInput ? { updated_input: updatedInput } : {}),
      ...(message ? { message } : {}),
    });
  }

  answer(
    requestId: string,
    answers: Record<string, string[]>,
    input: Record<string, unknown>
  ): void {
    this.writeFrame({ type: 'answer', request_id: requestId, answers, input });
  }

  abort(requestId: string): void {
    this.writeFrame({ type: 'abort', request_id: requestId });
  }

  private writeFrame(frame: Record<string, unknown>): boolean {
    if (this.ws?.readyState !== WebSocket.OPEN) return false;
    this.ws.send(JSON.stringify(frame));
    return true;
  }

  private open(): void {
    const startedAt = performance.now();
    let openedAt = startedAt;
    this.handlers.onStatus('connecting');
    const protocol = window.location.protocol === 'https:' ? 'wss:' : 'ws:';
    const since = this.getSince?.();
    const query = since === undefined ? '?history=stream' : `?since=${since}`;
    const wsUrl = `${protocol}//${window.location.host}/ws/chat/${this.sessionId}${query}`;
    const ws = transport.createWebSocket(wsUrl);
    this.ws = ws;
    // Give React a paint opportunity before asking for another history chunk.
    // A timer keeps backfill moving in a hidden or throttled tab.
    const acknowledgeHistory = () => {
      let first = 0;
      let second = 0;
      const acknowledge = () => {
        clearTimeout(fallback);
        cancelAnimationFrame(first);
        cancelAnimationFrame(second);
        if (this.ws === ws) this.writeFrame({ type: 'history_ready' });
      };
      const fallback = setTimeout(acknowledge, document.hidden ? 0 : 100);
      first = requestAnimationFrame(() => {
        second = requestAnimationFrame(acknowledge);
      });
    };
    ws.onopen = () => {
      openedAt = performance.now();
      this.delayMs = initialDelayMs;
      this.handlers.onStatus('connected');
    };
    ws.onmessage = (ev: MessageEvent) => {
      if (this.ws !== ws) return;
      const receivedAt = performance.now();
      const raw = String(ev.data);
      let frame: {
        type?: string;
        load_id?: string;
        protocol?: ChatProtocol;
        since?: number;
        last_seq?: number;
        reset?: boolean;
        backfill?: boolean;
        done?: boolean;
        records?: ConversationRecord[];
        record?: ConversationRecord;
        message?: string;
      };
      try {
        frame = JSON.parse(raw);
      } catch {
        return;
      }
      const parsedAt = performance.now();
      // Fallback to claude-stream-json for older daemons (rolling reload).
      if (frame.type === 'history') {
        this.handlers.onHistory(
          (frame.protocol as ChatProtocol) ?? 'claude-stream-json',
          frame.records ?? [],
          {
            loadId: frame.load_id,
            startedAt,
            openedAt,
            receivedAt,
            parsedAt,
            frameChars: raw.length,
          },
          {
            since: frame.since,
            lastSeq: frame.last_seq,
            reset: frame.reset,
            ...(frame.backfill ? { backfill: true } : {}),
          }
        );
        if (frame.backfill) acknowledgeHistory();
      } else if (frame.type === 'history_chunk') {
        this.handlers.onHistoryChunk?.(frame.records ?? [], frame.done === true);
        if (!frame.done) acknowledgeHistory();
      } else if (frame.type === 'record' && frame.record) {
        this.handlers.onRecord(frame.record);
      } else if (frame.type === 'error') {
        this.handlers.onError?.(String(frame.message ?? 'error'));
      }
    };
    ws.onclose = () => {
      if (this.closedByUser) return;
      // A superseded socket closing late must not orphan the live one.
      if (this.ws !== ws) return;
      this.handlers.onStatus('disconnected');
      this.scheduleReconnect();
    };
  }

  private scheduleReconnect(): void {
    if (this.closedByUser) return;
    const delay = this.delayMs;
    this.delayMs = Math.min(this.delayMs * 2, maxDelayMs);
    this.reconnectTimer = setTimeout(() => this.open(), delay);
  }
}
