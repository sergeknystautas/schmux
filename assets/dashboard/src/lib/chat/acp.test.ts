import { describe, it, expect } from 'vitest';
import { reduceRecords as reduceAny, resolvesRequest } from './reducer';
import type {
  AssistantTurn,
  Conversation,
  ConversationRecord,
  HarnessLine,
  PendingSegment,
  ToolSegment,
} from './types';
import mainOut from './__fixtures__/antigravity/main.out.jsonl?raw';

const P = 'antigravity-acp' as const;
const reduce = (records: ConversationRecord[]) => reduceAny(P, records);

const out = mainOut
  .split('\n')
  .filter(Boolean)
  .map((l) => JSON.parse(l) as unknown as HarnessLine);

const user = (id: string): ConversationRecord => ({ ts: 't', type: 'user_message', id, text: id });
const dispatch = (id: string): ConversationRecord => ({
  ts: 't',
  type: 'user_message_dispatch',
  id,
});
const harness = (line: unknown): ConversationRecord => ({
  ts: 't',
  type: 'harness',
  line: line as HarnessLine,
});
const control = (line: unknown): ConversationRecord => ({
  ts: 't',
  type: 'control',
  line: line as HarnessLine,
});
const allow = control({
  jsonrpc: '2.0',
  id: '1',
  result: { outcome: { outcome: 'selected', optionId: 'allow' } },
});
const cancel = control({ jsonrpc: '2.0', method: 'session/cancel', params: { sessionId: 's' } });

// The first fixture line of each turn (the line after the previous prompt response).
const turnStarts: Record<number, string> = {
  7: 'probe-10',
  13: 'probe-11',
  22: 'probe-12',
  32: 'probe-13',
  39: 'probe-14',
  42: 'probe-15',
};

// Fixture lines from..to (1-based, inclusive) as records, with the user
// message and dispatch marker the daemon writes before each turn, and any
// `before` records placed ahead of a line.
function recs(
  from: number,
  to: number,
  before: Record<number, ConversationRecord[]> = {}
): ConversationRecord[] {
  const records: ConversationRecord[] = [];
  for (let i = from; i <= to; i++) {
    if (turnStarts[i]) records.push(user(turnStarts[i]), dispatch(turnStarts[i]));
    records.push(...(before[i] ?? []), harness(out[i - 1]));
  }
  return records;
}

const chunkTexts = (from: number, to: number, kind: string) =>
  out
    .slice(from - 1, to)
    .map(
      (l) =>
        (l.params as { update?: { sessionUpdate: string; content?: { text: string } } } | undefined)
          ?.update
    )
    .filter((u) => u?.sessionUpdate === kind)
    .map((u) => u?.content?.text)
    .join('');

const lastTurn = (c: Conversation): AssistantTurn => {
  const turns = c.items.filter((i) => i.kind === 'assistant');
  return turns[turns.length - 1] as AssistantTurn;
};
const tools = (t: AssistantTurn) => t.segments.filter((s) => s.kind === 'tool') as ToolSegment[];
const pendings = (t: AssistantTurn) =>
  t.segments.filter((s) => s.kind === 'pending') as PendingSegment[];

const CALL = 'call_12989108328193424983';

describe('antigravity-acp reducer', () => {
  it('queues a user message until dispatched', () => {
    let c = reduce([user('m1')]);
    expect(c.items).toHaveLength(1);
    expect(c.items[0].kind).toBe('user');
    expect(c.phase).toBe('idle');
    c = reduce([user('m1'), dispatch('m1')]);
    expect(c.items.map((i) => i.kind)).toEqual(['user', 'assistant']);
    expect(lastTurn(c).end).toBeNull();
    expect(c.phase).toBe('running');
  });

  it('puts a turn directly after the message it dispatches', () => {
    const c = reduce([user('a'), user('b'), dispatch('a'), harness(out[6])]);
    expect(c.items.map((i) => i.kind)).toEqual(['user', 'assistant', 'user']);
    expect((c.items[1] as AssistantTurn).segments).toHaveLength(1);
  });

  it('streams prose from chunks', () => {
    const c = reduce(recs(7, 12));
    const t = lastTurn(c);
    expect(t.segments).toEqual([
      { kind: 'prose', text: chunkTexts(7, 12, 'agent_message_chunk'), streaming: false },
    ]);
    expect(t.segments[0]).toMatchObject({ text: expect.stringContaining('tmux') });
    expect(t.end).toEqual({ state: 'done' });
    expect(c.phase).toBe('idle');
  });

  it('renders a tool call with its permission card', () => {
    const t = lastTurn(reduce(recs(13, 16)));
    expect(tools(t)).toHaveLength(1);
    expect(tools(t)[0]).toMatchObject({
      id: CALL,
      name: 'run_command',
      input: { command: 'echo ok > spike.txt' },
      state: 'preparing',
    });
    const [card] = pendings(t);
    expect(card).toMatchObject({ requestId: '1', toolUseId: CALL, questions: null });
    expect(card.abortOnly).toBeUndefined();
    expect(t.segments.indexOf(card)).toBe(t.segments.indexOf(tools(t)[0]) + 1);
  });

  it('removes the card when the answer is recorded, then finishes the tool', () => {
    let c = reduce([...recs(13, 16), allow]);
    expect(pendings(lastTurn(c))).toHaveLength(0);
    c = reduce(recs(13, 21, { 17: [allow] }));
    const t = lastTurn(c);
    expect(tools(t)[0]).toMatchObject({
      state: 'done',
      result: 'Command exited with code 0.\n\nNo output from the command.',
    });
    expect(t.segments.map((s) => s.kind)).toEqual(['tool', 'prose']);
    expect(t.end).toEqual({ state: 'done' });
  });

  it('starts a new prose segment after a tool', () => {
    const chunk = (text: string) =>
      harness({
        method: 'session/update',
        params: {
          update: { sessionUpdate: 'agent_message_chunk', content: { type: 'text', text } },
        },
      });
    const c = reduce([
      user('m'),
      dispatch('m'),
      chunk('before '),
      chunk('tool'),
      harness(out[13]),
      chunk('after'),
    ]);
    const t = lastTurn(c);
    expect(t.segments.map((s) => s.kind)).toEqual(['prose', 'tool', 'prose']);
    expect(t.segments[0]).toMatchObject({ text: 'before tool' });
    expect(t.segments[2]).toMatchObject({ text: 'after' });
  });

  it('renders thinking', () => {
    const t = lastTurn(reduce(recs(22, 24)));
    expect(t.segments).toEqual([
      { kind: 'thinking', text: chunkTexts(22, 24, 'agent_thought_chunk') },
    ]);
    expect(t.thinking).toBe(true);
  });

  it('stops a cancelled turn', () => {
    const t = lastTurn(reduce(recs(22, 31, { 31: [cancel] })));
    expect(t.end).toEqual({ state: 'stopped' });
    expect(t.interrupted).toBe(true);
    expect(tools(t)[0].state).toBe('error');
  });

  it('clears an unanswered card on cancel', () => {
    expect(pendings(lastTurn(reduce(recs(32, 35))))).toHaveLength(1);
    const c = reduce(recs(32, 38, { 38: [cancel] }));
    expect(pendings(lastTurn(c))).toHaveLength(0);
    expect(lastTurn(c).end).toEqual({ state: 'stopped' });
  });

  it('shows nothing for /compact', () => {
    const t = lastTurn(reduce(recs(42, 43)));
    expect(t.segments).toEqual([]);
    expect(t.end).toEqual({ state: 'done' });
  });

  it('consumes session notifications', () => {
    const c = reduce(recs(1, 6));
    expect(c.items).toEqual([]);
    expect(c.phase).toBe('idle');
  });

  it('keeps a handshake failure in the transcript', () => {
    const failure = harness({ id: 3, error: { code: -32602, message: 'Unknown model ID: x' } });
    const c = reduce([failure]);
    const failed = c.items[0];
    expect(failed).toMatchObject({
      kind: 'assistant',
      end: { state: 'error', text: 'Unknown model ID: x' },
    });
    expect(c.phase).toBe('idle');
    expect(reduce([failure, user('hi')]).items[0]).toEqual(failed);
  });

  it('ends a turn in error on a prompt error', () => {
    const c = reduce([user('m'), dispatch('m'), harness({ id: 10, error: { message: 'boom' } })]);
    expect(lastTurn(c).end).toEqual({ state: 'error', text: 'boom' });
    expect(c.phase).toBe('idle');
  });

  it('ends a turn in error on another stop reason', () => {
    const c = reduce([
      user('m'),
      dispatch('m'),
      harness({ id: 10, result: { stopReason: 'max_tokens' } }),
    ]);
    expect(lastTurn(c).end).toEqual({ state: 'error', text: 'max_tokens' });
  });

  it('shows an abort-only card for another server request', () => {
    const c = reduce([
      user('m'),
      dispatch('m'),
      harness({ jsonrpc: '2.0', id: '9', method: 'fs/read_text_file', params: {} }),
    ]);
    expect(pendings(lastTurn(c))).toEqual([
      {
        kind: 'pending',
        requestId: '9',
        toolUseId: '',
        toolName: 'fs/read_text_file',
        input: {},
        questions: null,
        abortOnly: true,
      },
    ]);
  });

  it('registers each tool as an operation', () => {
    const key = `acp-tool:${CALL}`;
    let op = reduce(recs(13, 14)).activity.operations[key];
    expect(Object.keys(reduce(recs(13, 14)).activity.operations)).toEqual([key]);
    expect(op).toMatchObject({
      namespace: 'acp-tool',
      kind: 'acp-tool',
      id: CALL,
      toolId: CALL,
      title: 'echo ok > spike.txt',
      lifecycle: 'running',
    });
    op = reduce(recs(13, 18)).activity.operations[key];
    expect(op.lifecycle).toBe('finished');
  });

  it('settles an unfinished tool operation when the turn closes', () => {
    const key = `acp-tool:${CALL}`;
    const base = [user('m'), dispatch('m'), harness(out[13])];
    expect(reduce(base).activity.operations[key].lifecycle).toBe('running');
    const cancelled = reduce([...base, harness({ id: 10, result: { stopReason: 'cancelled' } })]);
    expect(cancelled.activity.operations[key].lifecycle).toBe('stopped');
    const ended = reduce([...base, harness({ id: 10, result: { stopReason: 'end_turn' } })]);
    expect(ended.activity.operations[key].lifecycle).toBe('status-unavailable');
  });

  it('opens a turn for content with no open turn', () => {
    const c = reduce([
      harness({
        method: 'session/update',
        params: {
          update: { sessionUpdate: 'agent_message_chunk', content: { type: 'text', text: 'hi' } },
        },
      }),
    ]);
    expect(c.items).toHaveLength(1);
    expect(lastTurn(c).segments).toEqual([{ kind: 'prose', text: 'hi', streaming: true }]);
    expect(c.phase).toBe('running');
  });

  it('creates the row for an unknown tool_call_update', () => {
    const t = lastTurn(reduce([harness(out[14])]));
    expect(tools(t)).toHaveLength(1);
    expect(tools(t)[0].id).toBe(CALL);
  });

  it('ignores a chunk whose content is not text', () => {
    const c = reduce([
      user('m'),
      dispatch('m'),
      harness({
        method: 'session/update',
        params: {
          update: {
            sessionUpdate: 'agent_message_chunk',
            content: { type: 'image', data: 'AAAA', mimeType: 'image/png' },
          },
        },
      }),
    ]);
    expect(lastTurn(c).segments).toEqual([]);
  });

  it('resolvesRequest mirrors the reducer', () => {
    expect(resolvesRequest(P, allow)).toBe('1');
    expect(resolvesRequest(P, cancel)).toBeNull();
    for (const line of out) expect(resolvesRequest(P, harness(line))).toBeNull();
    expect(resolvesRequest(P, user('m'))).toBeNull();
    expect(resolvesRequest(P, dispatch('m'))).toBeNull();
  });
});
