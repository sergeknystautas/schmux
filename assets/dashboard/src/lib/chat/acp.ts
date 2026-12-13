// Antigravity (`agy acp`) Agent Client Protocol dialect → the same Conversation
// model the Claude and Codex reducers produce. One rule per record; see the
// spec's "Page reducer" table. ACP sends no turn-started line, so a turn opens
// on schmux's user_message_dispatch marker and closes on the prompt response.
import {
  clearRetries,
  emptyActivity,
  updateOperation,
  upsertOperation,
  type ActivityState,
  type Operation,
  type OperationLifecycle,
} from './activity';
import {
  cloneTurn,
  closeTurn,
  newTurn,
  openTurn,
  replaceOpenTurn,
  resolvePending,
  type OpenTurn,
} from './reducer';
import type {
  AssistantTurn,
  Conversation,
  ConversationRecord,
  PendingSegment,
  Segment,
  ToolSegment,
  UserMessage,
} from './types';

// A JSON-RPC line in either direction. HarnessLine's `type` field does not
// exist on these, so the record's line is read through this shape.
interface AcpLine {
  id?: string | number | null;
  method?: string;
  params?: Record<string, unknown>;
  result?: Record<string, unknown>;
  error?: { message?: string };
}

interface ToolUpdate {
  toolCallId?: string;
  name?: string;
  title?: string;
  status?: string;
  rawInput?: Record<string, unknown>;
  content?: { type?: string; content?: { type?: string; text?: string } }[];
}

const FAILED_REQUEST = 'antigravity request failed';

export function applyAcpRecord(c: Conversation, r: ConversationRecord): Conversation {
  switch (r.type) {
    case 'user_message':
      return applyUserMessage(c, r);
    case 'user_message_dispatch':
      return applyDispatch(c, r.id);
    case 'control':
      return applyControl(c, r.line as unknown as AcpLine);
    case 'harness':
      return applyHarness(c, r.line as unknown as AcpLine, r.ts);
    default:
      return c;
  }
}

// acpResolvedRequestId mirrors the records applyControl uses to remove a
// pending segment: schmux's answer to a server request. useChatSocket clears
// the saved answers draft when a request resolves.
export function acpResolvedRequestId(r: ConversationRecord): string | null {
  if (r.type !== 'control') return null;
  const line = r.line as unknown as AcpLine;
  if (line.method === undefined && line.id != null && ('result' in line || 'error' in line))
    return String(line.id);
  return null;
}

// A user message is only a record of the user's words; it never opens a turn.
// The dispatch marker does, once schmux writes the prompt.
function applyUserMessage(
  c: Conversation,
  r: Extract<ConversationRecord, { type: 'user_message' }>
): Conversation {
  const msg: UserMessage = {
    kind: 'user',
    id: r.id,
    text: r.text ?? '',
    images: r.images ?? [],
    queued: false,
  };
  const baseActivity = c.activity.live ? c.activity : emptyActivity();
  const activity = { ...clearRetries(baseActivity), phase: null, acknowledgedAt: r.ts };
  return { ...c, items: [...c.items, msg], activity };
}

// The turn goes directly after its message, so a message held through the
// handshake does not end up below the answer to a later one.
function applyDispatch(c: Conversation, id: string): Conversation {
  if (openTurn(c)) return c;
  const at = c.items.findIndex((item) => item.kind === 'user' && item.id === id);
  const items = c.items.slice();
  items.splice(at < 0 ? items.length : at + 1, 0, newTurn());
  return { ...c, items, phase: 'running' };
}

function applyControl(c: Conversation, line: AcpLine): Conversation {
  const open = openTurn(c);
  if (!open) return c;
  if (line.method === 'session/cancel')
    return replaceOpenTurn(c, { ...cloneTurn(open), interrupted: true });
  if (line.method === undefined && line.id != null && ('result' in line || 'error' in line))
    return replaceOpenTurn(c, resolvePending(open, String(line.id)));
  return c;
}

function applyHarness(c: Conversation, line: AcpLine, ts: string): Conversation {
  if (line.method === 'session/update') return applyUpdate(c, line.params, ts);
  if (line.method !== undefined) {
    return line.id != null ? applyServerRequest(c, line, line.method) : c;
  }
  if (line.id == null) return c;
  if (line.error) return failTurn(c, line.error.message || FAILED_REQUEST, ts);
  const stop = line.result?.stopReason;
  const open = openTurn(c);
  if (typeof stop !== 'string' || !open) return c;
  if (stop === 'end_turn') return endTurn(c, open, { state: 'done' }, 'status-unavailable', ts);
  if (stop === 'cancelled') return endTurn(c, open, { state: 'stopped' }, 'stopped', ts);
  return endTurn(c, open, { state: 'error', text: stop }, 'status-unavailable', ts);
}

// An error answer closes the open turn, or becomes a failed turn of its own
// when none is open (a handshake failure, before any prompt).
function failTurn(c: Conversation, text: string, ts: string): Conversation {
  const open = openTurn(c);
  if (open) return endTurn(c, open, { state: 'error', text }, 'status-unavailable', ts);
  return {
    ...c,
    items: [...c.items, closeTurn(newTurn(), { state: 'error', text })],
    phase: 'idle',
  };
}

function endTurn(
  c: Conversation,
  open: OpenTurn,
  end: NonNullable<AssistantTurn['end']>,
  unfinished: OperationLifecycle,
  ts: string
): Conversation {
  const turn = cloneTurn(open);
  turn.segments = turn.segments.map((s) =>
    s.kind === 'prose' && s.streaming ? { ...s, streaming: false } : s
  );
  // closeTurn marks unfinished transcript tools; settle their activity rows
  // the same way so the panel does not report them running forever.
  let activity: ActivityState = c.activity;
  for (const s of turn.segments) {
    if (s.kind !== 'tool' || (s.state !== 'preparing' && s.state !== 'running')) continue;
    activity = updateOperation(activity, 'acp-tool', s.id, {
      lifecycle: unfinished,
      lastUpdateAt: ts,
      terminalAt: ts,
    });
  }
  return { ...replaceOpenTurn(c, closeTurn(turn, end)), activity };
}

// withOpenTurn applies fn to the open turn; content with no open turn (a
// resumed session, a record that starts mid-turn) opens one first.
function withOpenTurn(
  c: Conversation,
  fn: (t: OpenTurn) => OpenTurn,
  activity?: ActivityState
): Conversation {
  const open = openTurn(c);
  const base: Conversation = open
    ? c
    : { ...c, items: [...c.items, newTurn()], phase: 'running' as const };
  const turn = openTurn(base) as OpenTurn;
  return { ...replaceOpenTurn(base, fn(cloneTurn(turn))), activity: activity ?? base.activity };
}

function applyUpdate(
  c: Conversation,
  params: Record<string, unknown> | undefined,
  ts: string
): Conversation {
  const update = params?.update as Record<string, unknown> | undefined;
  switch (update?.sessionUpdate) {
    case 'agent_message_chunk':
      return appendText(c, 'prose', chunkText(update.content));
    case 'agent_thought_chunk':
      return appendText(c, 'thinking', chunkText(update.content));
    case 'tool_call':
    case 'tool_call_update':
      return upsertTool(c, update as ToolUpdate, ts);
    default:
      return c;
  }
}

function chunkText(content: unknown): string | null {
  const b = content as { type?: string; text?: unknown } | undefined;
  return b?.type === 'text' && typeof b.text === 'string' ? b.text : null;
}

// Consecutive chunks of one kind extend the last segment; anything else in
// between (a tool row, the other kind) starts a new one.
function appendText(
  c: Conversation,
  kind: 'prose' | 'thinking',
  text: string | null
): Conversation {
  if (text === null) return c;
  return withOpenTurn(c, (t) => {
    const last = t.segments[t.segments.length - 1];
    if (kind === 'prose') {
      t.thinking = false;
      if (last?.kind === 'prose')
        t.segments[t.segments.length - 1] = { ...last, text: last.text + text };
      else t.segments.push({ kind: 'prose', text, streaming: true });
    } else {
      t.thinking = true;
      if (last?.kind === 'thinking')
        t.segments[t.segments.length - 1] = { ...last, text: last.text + text };
      else t.segments.push({ kind: 'thinking', text });
    }
    return t;
  });
}

const toolStates: Record<string, ToolSegment['state']> = {
  pending: 'preparing',
  in_progress: 'running',
  completed: 'done',
  failed: 'error',
};
const toolLifecycles: Record<string, OperationLifecycle> = {
  pending: 'preparing',
  in_progress: 'running',
  completed: 'finished',
  failed: 'failed',
};

// tool_call and tool_call_update carry the full row each time; the update
// for an id never seen (a record that starts mid-turn) creates it.
function upsertTool(c: Conversation, u: ToolUpdate, ts: string): Conversation {
  const id = u.toolCallId;
  if (!id) return c;
  const lifecycle = toolLifecycles[u.status ?? ''] ?? 'status-unavailable';
  const op: Operation = {
    namespace: 'acp-tool',
    id,
    kind: 'acp-tool',
    title: u.title ?? u.name ?? id,
    ownerTurnId: null,
    parentId: null,
    lifecycle,
    rawStatus: u.status ?? null,
    firstObservedAt: ts,
    startTime: null,
    endTime: null,
    lastUpdateAt: ts,
    durationMs: null,
    latestActivity: null,
    usage: null,
    toolId: id,
    assignmentId: 0,
    outputFile: null,
    terminalAt: lifecycle === 'finished' || lifecycle === 'failed' ? ts : null,
  };
  const turn = withOpenTurn(
    c,
    (t) => {
      t.thinking = false;
      const si = t._items[id];
      const prev = si === undefined ? undefined : (t.segments[si] as ToolSegment);
      const rawInput = u.rawInput ?? {};
      const text = (u.content ?? [])
        .map((b) => b.content?.text)
        .filter((s): s is string => typeof s === 'string')
        .join('\n');
      const row: ToolSegment = {
        kind: 'tool',
        id,
        name: u.name ?? prev?.name ?? 'tool',
        // summarizeTool shows `command`, so the title rides there.
        input: { command: u.title, ...rawInput },
        inputJson: JSON.stringify(rawInput),
        result: text || prev?.result || '',
        state: toolStates[u.status ?? ''] ?? prev?.state ?? 'running',
        subtools: [],
      };
      if (si === undefined) t._items[id] = t.segments.push(row) - 1;
      else t.segments[si] = row;
      return t;
    },
    upsertOperation(c.activity, op)
  );
  return turn;
}

function applyServerRequest(c: Conversation, line: AcpLine, method: string): Conversation {
  const params = line.params ?? {};
  const requestId = String(line.id);
  if (method !== 'session/request_permission') {
    return addPending(c, undefined, {
      kind: 'pending',
      requestId,
      toolUseId: '',
      toolName: method,
      input: params,
      questions: null,
      abortOnly: true,
    });
  }
  const call = (params.toolCall ?? {}) as ToolUpdate;
  return addPending(c, call.toolCallId, {
    kind: 'pending',
    requestId,
    toolUseId: call.toolCallId ?? '',
    toolName: call.name ?? '',
    input: { command: call.title, ...(call.rawInput ?? {}) },
    questions: null,
  });
}

// The card goes directly after the row it asks about, at the end when none.
function addPending(c: Conversation, toolCallId: string | undefined, pending: PendingSegment) {
  return withOpenTurn(c, (t) => {
    const si = toolCallId === undefined ? undefined : t._items[toolCallId];
    const at = si === undefined ? t.segments.length : si + 1;
    t.segments.splice(at, 0, pending as Segment);
    for (const k of Object.keys(t._items)) if (t._items[k] >= at) t._items[k]++;
    return t;
  });
}
