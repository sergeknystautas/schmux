import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest';
import { renderHook, act } from '@testing-library/react';
import { useChatSocket } from './useChatSocket';
import { markSessionNavigation } from '../lib/chat/loadTelemetry';
import { capturedActivity } from '../lib/chat/__fixtures__/activity';
import { selectActivity } from '../lib/chat/activity-selector';
import type { ConversationRecord } from '../lib/chat/types';
import { setTransport } from '../lib/transport';
import {
  getCachedConversation,
  resetConversationCacheForTests,
  setCachedConversation,
} from '../lib/chat/conversation-cache';
import { emptyConversation, reduceRecords } from '../lib/chat/reducer';

class MockWebSocket {
  static instances: MockWebSocket[] = [];
  onopen: (() => void) | null = null;
  onmessage: ((ev: { data: string }) => void) | null = null;
  onclose: ((ev: { code: number }) => void) | null = null;
  onerror: (() => void) | null = null;
  close = vi.fn();
  readyState = 0;
  sent: string[] = [];
  constructor(public url: string) {
    MockWebSocket.instances.push(this);
  }
  send(data: string) {
    this.sent.push(data);
  }
}

function lastWS(): MockWebSocket {
  return MockWebSocket.instances[MockWebSocket.instances.length - 1];
}

beforeEach(() => {
  MockWebSocket.instances = [];
  resetConversationCacheForTests();
  setTransport({
    createWebSocket: (url: string) => new MockWebSocket(url) as unknown as WebSocket,
    fetch: () => Promise.resolve(new Response()),
  });
});

afterEach(() => {
  vi.unstubAllGlobals();
  setTransport({
    createWebSocket: (url: string) => new WebSocket(url),
    fetch: (input, init) => window.fetch(input, init),
  });
});

describe('useChatSocket', () => {
  it('shows recent history first and caches only the complete ordered replay', () => {
    const { result } = renderHook(() => useChatSocket('stream', true));
    const ws = lastWS();
    const older = { seq: 1, ts: 't1', type: 'user_message', id: 'u1', text: 'older' } as const;
    const middle = { seq: 2, ts: 't2', type: 'user_message', id: 'u2', text: 'middle' } as const;
    const recent = { seq: 3, ts: 't3', type: 'user_message', id: 'u3', text: 'recent' } as const;
    const live = { seq: 4, ts: 't4', type: 'user_message', id: 'u4', text: 'live' } as const;
    const receive = (frame: object) => act(() => ws.onmessage?.({ data: JSON.stringify(frame) }));
    const messages = () =>
      result.current.conversation.items.flatMap((item) =>
        item.kind === 'user' ? [item.text] : []
      );

    receive({ type: 'history', last_seq: 3, backfill: true, records: [recent] });
    expect(messages()).toEqual(['recent']);
    expect(getCachedConversation('stream')).toBeUndefined();

    receive({ type: 'history_chunk', records: [older] });
    expect(messages()).toEqual(['older', 'recent']);
    expect(result.current.historyLoaded).toBe(false);

    receive({ type: 'record', record: live });
    expect(messages()).toEqual(['older', 'recent', 'live']);

    receive({ type: 'history_chunk', records: [middle], done: true });
    expect(result.current.historyLoaded).toBe(true);
    expect(result.current.conversation).toEqual(
      reduceRecords('claude-stream-json', [older, middle, recent, live])
    );
    expect(getCachedConversation('stream')).toMatchObject({
      lastSeq: 3,
      conversation: reduceRecords('claude-stream-json', [older, middle, recent]),
    });
  });

  it('reports a load sample after the history renders', async () => {
    const fetchMock = vi.fn(
      (_input: RequestInfo | URL, _init?: RequestInit) => new Promise<Response>(() => {})
    );
    vi.stubGlobal('fetch', fetchMock);
    markSessionNavigation('s1');
    const { unmount } = renderHook(() => useChatSocket('s1', true));
    const ws = lastWS();
    act(() => {
      ws.onopen?.();
      ws.onmessage?.({
        data: JSON.stringify({
          type: 'history',
          load_id: 'load-basic',
          protocol: 'claude-stream-json',
          records: [{ ts: 't', type: 'user_message', id: 'u1', text: 'hello' }],
        }),
      });
    });
    await act(
      () =>
        new Promise<void>((resolve) => {
          requestAnimationFrame(() => requestAnimationFrame(() => resolve()));
        })
    );
    expect(fetchMock).toHaveBeenCalledOnce();
    const request = fetchMock.mock.calls[0][1];
    const sample = JSON.parse(String(request?.body)).loads[0];
    expect(sample).toMatchObject({
      sessionId: 's1',
      loadId: 'load-basic',
      start: 'click',
      records: 1,
    });
    expect(sample.reduction).toBeUndefined();
    expect(sample.frameChars).toBeGreaterThan(0);
    expect(sample.totalMs).toBeGreaterThanOrEqual(0);
    unmount();
  });

  it('captures reducer work by record category only when detailed telemetry is enabled', async () => {
    const fetchMock = vi.fn(
      (_input: RequestInfo | URL, _init?: RequestInit) => new Promise<Response>(() => {})
    );
    vi.stubGlobal('fetch', fetchMock);
    const { result, unmount } = renderHook(() => useChatSocket('detailed', true, undefined, true));
    act(() => {
      lastWS().onopen?.();
      lastWS().onmessage?.({
        data: JSON.stringify({
          type: 'history',
          load_id: 'load-detailed',
          protocol: 'claude-stream-json',
          records: [{ ts: 't', type: 'user_message', id: 'u1', text: 'hello' }],
        }),
      });
    });
    await act(
      () =>
        new Promise<void>((resolve) => {
          requestAnimationFrame(() => requestAnimationFrame(() => resolve()));
        })
    );
    const sample = JSON.parse(String(fetchMock.mock.calls[0][1]?.body)).loads[0];
    expect(sample).toMatchObject({ sessionId: 'detailed', loadId: 'load-detailed', records: 1 });
    expect(sample.reduction).toMatchObject({
      items: 2,
      turns: 1,
      categories: [{ category: 'user_message', records: 1 }],
    });
    expect(result.current.conversation.items).toHaveLength(2);
    unmount();
  });

  it('measures a reconnect from its socket attempt', async () => {
    const fetchMock = vi.fn(
      (_input: RequestInfo | URL, _init?: RequestInit) => new Promise<Response>(() => {})
    );
    vi.stubGlobal('fetch', fetchMock);
    vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout'] });
    const { unmount } = renderHook(() => useChatSocket('s1', true));
    act(() => {
      lastWS().onclose?.({ code: 1006 });
      vi.advanceTimersByTime(500);
    });
    vi.useRealTimers();
    expect(MockWebSocket.instances).toHaveLength(2);
    act(() => {
      lastWS().onopen?.();
      lastWS().onmessage?.({
        data: JSON.stringify({ type: 'history', protocol: 'claude-stream-json', records: [] }),
      });
    });
    await act(
      () =>
        new Promise<void>((resolve) => {
          requestAnimationFrame(() => requestAnimationFrame(() => resolve()));
        })
    );
    const sample = JSON.parse(String(fetchMock.mock.calls[0][1]?.body)).loads[0];
    expect(sample).toMatchObject({ sessionId: 's1', start: 'reconnect', routeToSocketMs: 0 });
    unmount();
  });

  it('builds the conversation from history then live records', async () => {
    const { result } = renderHook(() => useChatSocket('s1', true));
    const ws = lastWS();
    act(() => {
      ws.onopen?.();
      ws.onmessage?.({
        data: JSON.stringify({
          type: 'history',
          protocol: 'claude-stream-json',
          records: [{ ts: 't', type: 'user_message', id: 'u1', text: 'hello' }],
        }),
      });
    });
    expect(result.current.status).toBe('connected');
    expect(result.current.conversation.items[0]).toMatchObject({ kind: 'user', text: 'hello' });
    expect(result.current.conversation.phase).toBe('running');
    act(() => {
      ws.onmessage?.({
        data: JSON.stringify({
          type: 'record',
          record: { ts: 't', type: 'harness', line: { type: 'result', subtype: 'success' } },
        }),
      });
    });
    // Live records apply on the next animation frame; flush it.
    await act(async () => {
      await new Promise<void>((r) => requestAnimationFrame(() => r()));
    });
    expect(result.current.conversation.phase).toBe('idle');
  });

  it('loads an ended session without carrying over the previous session conversation', () => {
    const { result, rerender } = renderHook(
      ({ sessionId, running }) => useChatSocket(sessionId, running),
      { initialProps: { sessionId: 's1', running: true } }
    );
    const first = lastWS();
    act(() => {
      first.onopen?.();
      first.onmessage?.({
        data: JSON.stringify({
          type: 'history',
          protocol: 'claude-stream-json',
          records: [{ ts: 't1', type: 'user_message', id: 'u1', text: 'session one' }],
        }),
      });
    });
    expect(JSON.stringify(result.current.conversation.items)).toContain('session one');

    rerender({ sessionId: 's2', running: false });

    expect(MockWebSocket.instances).toHaveLength(2);
    expect(result.current.conversation.items).toEqual([]);
    const ended = lastWS();
    act(() => {
      ended.onopen?.();
      ended.onmessage?.({
        data: JSON.stringify({
          type: 'history',
          protocol: 'claude-stream-json',
          records: [{ ts: 't2', type: 'user_message', id: 'u2', text: 'session two' }],
        }),
      });
    });
    expect(result.current.status).toBe('gone');
    expect(JSON.stringify(result.current.conversation.items)).toContain('session two');
    expect(JSON.stringify(result.current.conversation.items)).not.toContain('session one');
    expect(ended.close).toHaveBeenCalledOnce();
  });

  it('send writes a frame through the socket', () => {
    const { result } = renderHook(() => useChatSocket('s1', true));
    const ws = lastWS();
    let accepted = false;
    act(() => {
      ws.readyState = 1;
      ws.onopen?.();
      accepted = result.current.send('hi', []);
    });
    expect(accepted).toBe(true);
    expect(JSON.parse(ws.sent[0])).toEqual({ type: 'send', text: 'hi', images: [] });
  });

  it('useChatSocket.send returns false when the socket ref is empty', () => {
    const { result } = renderHook(() => useChatSocket(undefined, true));
    expect(MockWebSocket.instances).toHaveLength(0);
    expect(result.current.send('hi', [])).toBe(false);
  });

  it('batches live records into one update per animation frame', async () => {
    const { result } = renderHook(() => useChatSocket('s1', true));
    // Establish baseline: history frame triggers one update.
    const ws = lastWS();
    act(() => {
      ws.onopen?.();
      ws.onmessage?.({
        data: JSON.stringify({
          type: 'history',
          protocol: 'claude-stream-json',
          records: [{ ts: 't0', type: 'user_message', id: 'u0', text: 'hello' }],
        }),
      });
    });
    const baseline = result.current.conversation.items.length;
    // Push three live records synchronously: none should be visible yet.
    act(() => {
      ws.onmessage?.({
        data: JSON.stringify({
          type: 'record',
          record: {
            ts: 't1',
            type: 'harness',
            line: {
              type: 'stream_event',
              event: {
                type: 'content_block_start',
                index: 0,
                content_block: { type: 'text', text: '' },
              },
            },
          },
        }),
      });
      ws.onmessage?.({
        data: JSON.stringify({
          type: 'record',
          record: {
            ts: 't2',
            type: 'harness',
            line: {
              type: 'stream_event',
              event: {
                type: 'content_block_delta',
                index: 0,
                delta: { type: 'text_delta', text: 'a' },
              },
            },
          },
        }),
      });
      ws.onmessage?.({
        data: JSON.stringify({
          type: 'record',
          record: {
            ts: 't3',
            type: 'harness',
            line: {
              type: 'stream_event',
              event: {
                type: 'content_block_delta',
                index: 0,
                delta: { type: 'text_delta', text: 'b' },
              },
            },
          },
        }),
      });
    });
    // Before the frame fires, only the baseline is visible.
    expect(result.current.conversation.items.length).toBe(baseline);
    // Flush the pending animation frame.
    await act(async () => {
      await new Promise<void>((r) => requestAnimationFrame(() => r()));
    });
    // All three records landed in one update: baseline + the assistant turn
    // with the deltas combined as "ab" in a single prose segment.
    const after = result.current.conversation.items;
    expect(after.length).toBe(baseline);
    const turn = after[after.length - 1] as { segments: { kind: string; text?: string }[] };
    const prose = turn.segments.find((s) => s.kind === 'prose');
    expect(prose?.text).toBe('ab');
  });
});

describe('durable conversation cache', () => {
  it('resumes from cached durable state and keeps overlays out of the cache', async () => {
    const { result, unmount } = renderHook(() => useChatSocket('resume', true));
    expect(lastWS().url).not.toContain('since=');
    act(() => {
      lastWS().onopen?.();
      lastWS().onmessage?.({
        data: JSON.stringify({
          type: 'history',
          load_id: 'cold',
          protocol: 'claude-stream-json',
          last_seq: 1,
          reset: false,
          records: [
            { seq: 1, ts: 't', type: 'user_message', id: 'u1', text: 'hello' },
            { ts: 't', type: 'user_message_queue', id: 'u1', queued: true },
          ],
        }),
      });
    });
    expect(getCachedConversation('resume')?.lastSeq).toBe(1);
    expect(getCachedConversation('resume')?.conversation.items[0]).toMatchObject({
      queued: false,
    });
    expect(result.current.conversation.items[0]).toMatchObject({ queued: true });

    // A live record renders but leaves the durable snapshot untouched.
    const assistant = {
      seq: 2,
      ts: 't',
      type: 'harness',
      line: { type: 'assistant', message: { content: [{ type: 'text', text: 'hi' }] } },
    };
    const cachedBeforeLive = JSON.stringify(getCachedConversation('resume'));
    act(() => {
      lastWS().onmessage?.({ data: JSON.stringify({ type: 'record', record: assistant }) });
    });
    await act(() => new Promise<void>((resolve) => requestAnimationFrame(() => resolve())));
    expect(result.current.conversation.items[1]).toMatchObject({
      segments: [{ kind: 'prose', text: 'hi' }],
    });
    expect(JSON.stringify(getCachedConversation('resume'))).toBe(cachedBeforeLive);

    vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout'] });
    act(() => {
      lastWS().onclose?.({ code: 1006 });
      vi.advanceTimersByTime(500);
    });
    vi.useRealTimers();
    expect(lastWS().url).toContain('/ws/chat/resume?since=1');
    act(() => {
      lastWS().onopen?.();
      lastWS().onmessage?.({
        data: JSON.stringify({
          type: 'history',
          load_id: 'delta',
          protocol: 'claude-stream-json',
          since: 1,
          last_seq: 3,
          reset: false,
          records: [
            assistant,
            { seq: 3, ts: 't', type: 'harness', line: { type: 'result', subtype: 'success' } },
          ],
        }),
      });
    });
    // Cached prefix plus delta: the user message came from the cache, and
    // the live-rendered assistant text appears once (from the delta), not twice.
    expect(result.current.conversation.phase).toBe('idle');
    expect(result.current.conversation.items).toHaveLength(2);
    expect(result.current.conversation.items[0]).toMatchObject({ text: 'hello', queued: false });
    expect(result.current.conversation.items[1]).toMatchObject({
      segments: [{ kind: 'prose', text: 'hi' }],
    });
    expect(getCachedConversation('resume')?.lastSeq).toBe(3);
    unmount();
  });

  it('reports resume fields in the load sample of a delta load', async () => {
    const fetchMock = vi.fn(
      (_input: RequestInfo | URL, _init?: RequestInit) => new Promise<Response>(() => {})
    );
    vi.stubGlobal('fetch', fetchMock);
    setCachedConversation('delta', {
      protocol: 'claude-stream-json',
      lastSeq: 4,
      conversation: emptyConversation(),
    });
    const { unmount } = renderHook(() => useChatSocket('delta', true));
    act(() => {
      lastWS().onopen?.();
      lastWS().onmessage?.({
        data: JSON.stringify({
          type: 'history',
          protocol: 'claude-stream-json',
          since: 4,
          last_seq: 5,
          reset: false,
          records: [
            { seq: 5, ts: 't', type: 'user_message', id: 'u5', text: 'new' },
            { ts: 't', type: 'user_message_queue', id: 'u5', queued: true },
          ],
        }),
      });
    });
    await act(
      () =>
        new Promise<void>((resolve) => {
          requestAnimationFrame(() => requestAnimationFrame(() => resolve()));
        })
    );
    const sample = JSON.parse(String(fetchMock.mock.calls[0][1]?.body)).loads[0];
    expect(sample).toMatchObject({
      records: 2,
      cacheHit: true,
      since: 4,
      lastSeq: 5,
      durableRecords: 1,
    });
    unmount();
  });

  it('rebuilds from empty when the daemon resets a delta request', () => {
    setCachedConversation('reset', {
      protocol: 'claude-stream-json',
      lastSeq: 9,
      conversation: reduceRecords('claude-stream-json', [
        { ts: 't', type: 'user_message', id: 'old', text: 'stale' },
      ]),
    });
    const { result, unmount } = renderHook(() => useChatSocket('reset', true));
    expect(lastWS().url).toContain('/ws/chat/reset?since=9');
    act(() => {
      lastWS().onopen?.();
      lastWS().onmessage?.({
        data: JSON.stringify({
          type: 'history',
          protocol: 'claude-stream-json',
          last_seq: 1,
          reset: true,
          records: [{ seq: 1, ts: 't', type: 'user_message', id: 'u1', text: 'fresh' }],
        }),
      });
    });
    const rendered = JSON.stringify(result.current.conversation.items);
    expect(rendered).toContain('fresh');
    expect(rendered).not.toContain('stale');
    expect(getCachedConversation('reset')?.lastSeq).toBe(1);
    unmount();
  });

  it('treats a legacy history frame as a cold load', () => {
    setCachedConversation('legacy', {
      protocol: 'claude-stream-json',
      lastSeq: 9,
      conversation: emptyConversation(),
    });
    const { result, unmount } = renderHook(() => useChatSocket('legacy', true));
    act(() => {
      lastWS().onopen?.();
      lastWS().onmessage?.({
        data: JSON.stringify({
          type: 'history',
          protocol: 'claude-stream-json',
          records: [{ ts: 't', type: 'user_message', id: 'u1', text: 'full' }],
        }),
      });
    });
    expect(JSON.stringify(result.current.conversation.items)).toContain('full');
    expect(getCachedConversation('legacy')).toBeUndefined();
    unmount();
  });
});

describe('historyLoaded', () => {
  it('is false until the history frame arrives, then true', () => {
    const { result } = renderHook(() => useChatSocket('s1', true));
    expect(result.current.historyLoaded).toBe(false);
    const ws = lastWS();
    act(() => {
      ws.onopen?.();
    });
    expect(result.current.historyLoaded).toBe(false);
    act(() => {
      ws.onmessage?.({
        data: JSON.stringify({ type: 'history', protocol: 'claude-stream-json', records: [] }),
      });
    });
    expect(result.current.historyLoaded).toBe(true);
  });

  it('resets to false on reconnect and back to true on the new history', async () => {
    const { result } = renderHook(() => useChatSocket('s1', true));
    act(() => {
      lastWS().onopen?.();
      lastWS().onmessage?.({
        data: JSON.stringify({ type: 'history', protocol: 'claude-stream-json', records: [] }),
      });
    });
    expect(result.current.historyLoaded).toBe(true);
    act(() => {
      lastWS().onclose?.({ code: 1006 });
    });
    // Reconnect is scheduled with a 500ms backoff; wait for the new socket to
    // be created before driving its onopen/onmessage handlers.
    await act(async () => {
      await new Promise<void>((r) => setTimeout(r, 600));
    });
    expect(MockWebSocket.instances.length).toBe(2);
    expect(result.current.historyLoaded).toBe(false);
    act(() => {
      lastWS().onopen?.();
    });
    expect(result.current.historyLoaded).toBe(false);
    act(() => {
      lastWS().onmessage?.({
        data: JSON.stringify({ type: 'history', protocol: 'claude-stream-json', records: [] }),
      });
    });
    expect(result.current.historyLoaded).toBe(true);
  });
});

describe('onRequestResolved', () => {
  it('fires for resolution records in history and live traffic', () => {
    const onRequestResolved = vi.fn();
    renderHook(() => useChatSocket('s1', true, onRequestResolved));
    const ws = lastWS();
    act(() => {
      ws.onopen?.();
      ws.onmessage?.({
        data: JSON.stringify({
          type: 'history',
          protocol: 'claude-stream-json',
          records: [
            {
              ts: 't',
              type: 'control',
              line: { type: 'control_response', response: { request_id: 'r1' } },
            },
          ],
        }),
      });
    });
    expect(onRequestResolved).toHaveBeenCalledWith('r1');
    act(() => {
      ws.onmessage?.({
        data: JSON.stringify({
          type: 'record',
          record: {
            ts: 't',
            type: 'harness',
            line: { type: 'control_cancel_request', request_id: 'r2' },
          },
        }),
      });
    });
    expect(onRequestResolved).toHaveBeenCalledWith('r2');
    expect(onRequestResolved).toHaveBeenCalledTimes(2);
  });
});

describe('activity across a real socket reconnect', () => {
  it.each(['background', 'agent'] as const)(
    'rebuilds %s from durable history, discards buffered deltas and applies a late live result once',
    async (name) => {
      const records = capturedActivity(name);
      const split = records.findIndex(
        (r) => r.type === 'harness' && r.line.subtype === 'task_notification'
      );
      expect(split).toBeGreaterThan(0);
      const prefix = records.slice(0, split);
      const tail = records.slice(split);
      expect(tail.length).toBeGreaterThan(0);
      const delta: ConversationRecord = {
        type: 'harness',
        ts: records[0].ts,
        line: {
          type: 'stream_event',
          event: {
            type: 'content_block_start',
            index: 91,
            content_block: { type: 'text', text: 'transient only' },
          },
        },
      };
      const { result } = renderHook(() => useChatSocket('activity-reconnect', true));
      const original = lastWS();
      const history = (ws: MockWebSocket, records: ConversationRecord[]) =>
        ws.onmessage?.({
          data: JSON.stringify({ type: 'history', protocol: 'claude-stream-json', records }),
        });
      const live = (ws: MockWebSocket, record: ConversationRecord) =>
        ws.onmessage?.({ data: JSON.stringify({ type: 'record', record }) });
      const flush = () =>
        act(async () => {
          await new Promise<void>((resolve) => requestAnimationFrame(() => resolve()));
        });
      act(() => {
        original.onopen?.();
        history(original, []);
        live(original, prefix[0]);
        live(original, delta); // Delivered live, absent from the durable prefix.
        prefix.slice(1).forEach((r) => live(original, r));
      });
      await flush();
      act(() => tail.forEach((r) => live(original, r)));
      await flush();
      const now = Date.parse(tail[0].ts) + 1000;
      const expected = selectActivity(result.current.conversation, { kind: 'connected' }, { now });
      act(() => {
        // A buffered live update from the old socket must not be replayed after history.
        live(original, delta);
        original.onclose?.({ code: 1006 });
      });
      await act(async () => {
        await new Promise((resolve) => setTimeout(resolve, 600));
      });
      expect(result.current.historyLoaded).toBe(false);
      const replacement = lastWS();
      expect(replacement).not.toBe(original);
      act(() => {
        replacement.onopen?.();
        history(replacement, prefix);
        tail.forEach((r) => live(replacement, r));
      });
      await flush();
      const actual = selectActivity(result.current.conversation, { kind: 'connected' }, { now });
      expect(actual).toEqual(expected);
      const task = tail[0];
      if (task.type !== 'harness') throw new Error('missing notification');
      expect(
        actual.rows.filter((row) => row.key.endsWith(':' + String(task.line.task_id)))
      ).toEqual([]);
      const outcome = Object.values(result.current.conversation.activity.operations).find(
        (op) => op.id === String(task.line.task_id)
      );
      expect(outcome?.lifecycle).toBe('finished');
      expect(JSON.stringify(result.current.conversation.items)).not.toContain('transient only');
    }
  );
});
