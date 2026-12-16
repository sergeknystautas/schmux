import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest';
import { ChatSocket } from './socket';
import type { ChatHistoryMetadata, ChatSocketStatus } from './socket';
import { setTransport } from '../transport';
import type { ConversationRecord } from './types';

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

function openWS(ws: MockWebSocket) {
  ws.readyState = 1;
  ws.onopen?.();
}

function msg(ws: MockWebSocket, data: unknown) {
  ws.onmessage?.({ data: JSON.stringify(data) });
}

const records: ConversationRecord[] = [
  { ts: 't', type: 'user_message', id: 'u1', text: 'earlier' },
];

let statuses: ChatSocketStatus[] = [];
let history: { protocol: string; records: ConversationRecord[] }[] = [];
let live: ConversationRecord[] = [];

beforeEach(() => {
  MockWebSocket.instances = [];
  statuses = [];
  history = [];
  live = [];
  vi.useFakeTimers();
  setTransport({
    createWebSocket: (url: string) => new MockWebSocket(url) as unknown as WebSocket,
    fetch: () => Promise.resolve(new Response()),
  });
});

afterEach(() => {
  vi.useRealTimers();
  setTransport({
    createWebSocket: (url: string) => new WebSocket(url),
    fetch: (input, init) => window.fetch(input, init),
  });
});

function newSocket(): ChatSocket {
  return new ChatSocket('s1', {
    onStatus: (s) => statuses.push(s),
    onHistory: (p, r) => history.push({ protocol: p, records: r }),
    onRecord: (r) => live.push(r),
  });
}

describe('ChatSocket', () => {
  it('connects to /ws/chat/{id} and reports connecting then connected', () => {
    const s = newSocket();
    s.connect();
    expect(MockWebSocket.instances).toHaveLength(1);
    expect(lastWS().url).toMatch(/ws:\/\/localhost.*\/ws\/chat\/s1\?history=stream$/);
    expect(statuses).toEqual(['connecting']);
    openWS(lastWS());
    expect(statuses).toEqual(['connecting', 'connected']);
  });

  it('dispatches history and record frames', () => {
    const s = newSocket();
    s.connect();
    const ws = lastWS();
    msg(ws, { type: 'history', protocol: 'claude-stream-json', records });
    expect(history).toEqual([{ protocol: 'claude-stream-json', records }]);
    const rec: ConversationRecord = { ts: 't', type: 'user_message', id: 'u2', text: 'live' };
    msg(ws, { type: 'record', record: rec });
    expect(live).toEqual([rec]);
  });

  it('passes the protocol from the history frame', () => {
    let seen = '';
    const s = new ChatSocket('s1', {
      onHistory: (p) => {
        seen = p;
      },
      onRecord: () => {},
      onStatus: () => {},
    });
    s.connect();
    const ws = lastWS();
    openWS(ws);
    msg(ws, { type: 'history', protocol: 'codex-app-server', records: [] });
    expect(seen).toBe('codex-app-server');
    s.close();
  });

  it('ChatSocket.send returns false without an open socket and true after open', () => {
    const s = newSocket();
    expect(s.send('before connect', [])).toBe(false);
    s.connect();
    const ws = lastWS();
    expect(s.send('while connecting', [])).toBe(false);
    openWS(ws);
    expect(s.send('hi', [])).toBe(true);
    expect(ws.sent.map((f) => JSON.parse(f))).toEqual([{ type: 'send', text: 'hi', images: [] }]);
    s.close();
  });

  it('writes client frames', () => {
    const s = newSocket();
    s.connect();
    const ws = lastWS();
    openWS(ws);
    s.send('hi', []);
    s.interrupt();
    s.permission('r', false, undefined, 'no');
    s.answer('r2', { q: ['A'] }, { questions: [] });
    s.abort('r3');
    expect(JSON.parse(ws.sent[0])).toEqual({ type: 'send', text: 'hi', images: [] });
    expect(JSON.parse(ws.sent[1])).toEqual({ type: 'interrupt' });
    expect(JSON.parse(ws.sent[2])).toEqual({
      type: 'permission',
      request_id: 'r',
      allow: false,
      message: 'no',
    });
    expect(JSON.parse(ws.sent[3])).toEqual({
      type: 'answer',
      request_id: 'r2',
      answers: { q: ['A'] },
      input: { questions: [] },
    });
    expect(JSON.parse(ws.sent[4])).toEqual({ type: 'abort', request_id: 'r3' });
  });

  it('appends the latest since value on every connection', () => {
    let since: number | undefined;
    const s = new ChatSocket(
      's1',
      {
        onHistory: () => {},
        onRecord: () => {},
        onStatus: () => {},
      },
      () => since
    );
    since = 7;
    s.connect();
    expect(lastWS().url).toContain('/ws/chat/s1?since=7');
    lastWS().onclose?.({ code: 1006 });
    since = 12;
    vi.advanceTimersByTime(500);
    expect(lastWS().url).toContain('/ws/chat/s1?since=12');
    s.close();
  });

  it('omits since before a cache entry exists', () => {
    const s = new ChatSocket(
      's1',
      {
        onHistory: () => {},
        onRecord: () => {},
        onStatus: () => {},
      },
      () => undefined
    );
    s.connect();
    expect(lastWS().url).not.toContain('since=');
    s.close();
  });

  it('passes history metadata to onHistory', () => {
    const seen: ChatHistoryMetadata[] = [];
    const s = new ChatSocket('s1', {
      onHistory: (_p, _r, _t, metadata) => seen.push(metadata),
      onRecord: () => {},
      onStatus: () => {},
    });
    s.connect();
    msg(lastWS(), {
      type: 'history',
      protocol: 'claude-stream-json',
      since: 2,
      last_seq: 3,
      reset: false,
      records,
    });
    expect(seen).toEqual([{ since: 2, lastSeq: 3, reset: false }]);
    s.close();
  });

  it('reconnects with backoff after an unexpected close', () => {
    const s = newSocket();
    s.connect();
    openWS(lastWS());
    lastWS().onclose?.({ code: 1006 });
    expect(statuses).toEqual(['connecting', 'connected', 'disconnected']);
    expect(MockWebSocket.instances).toHaveLength(1);
    vi.advanceTimersByTime(500);
    expect(MockWebSocket.instances).toHaveLength(2);
    expect(statuses[3]).toBe('connecting');
  });

  it('does not reconnect after close()', () => {
    const s = newSocket();
    s.connect();
    s.close();
    lastWS().onclose?.({ code: 1000 });
    vi.advanceTimersByTime(5000);
    expect(MockWebSocket.instances).toHaveLength(1);
  });
});
