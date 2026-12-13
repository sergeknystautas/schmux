// Shared dispatcher and turn helpers for chat reducers. The per-protocol
// logic lives in claude.ts and codex.ts; this file owns the rule both
// protocols follow and the per-turn state machine they drive.
import { emptyActivity, operationForTool, type ActivityState } from './activity';
import type {
  AssistantTurn,
  ChatProtocol,
  Conversation,
  ConversationRecord,
  PendingSegment,
} from './types';
import { acpResolvedRequestId, applyAcpRecord } from './acp';
import { applyClaudeRecord, claudeResolvedRequestId } from './claude';
import { applyCodexQueueState, applyCodexRecord, codexResolvedRequestId } from './codex';

export interface OpenTurn extends AssistantTurn {
  _blocks: Record<number, number>;
  _thinkingIndex: number | null;
  _items: Record<string, number>;
}

export function emptyConversation(): Conversation {
  return { items: [], phase: 'idle', activity: emptyActivity() };
}

export function newTurn(): OpenTurn {
  return {
    kind: 'assistant',
    segments: [],
    end: null,
    interrupted: false,
    thinking: false,
    _blocks: {},
    _thinkingIndex: null,
    _items: {},
  };
}

export function openTurn(c: Conversation): OpenTurn | null {
  for (let i = c.items.length - 1; i >= 0; i--) {
    const it = c.items[i];
    if (it.kind === 'assistant') return it.end === null ? (it as OpenTurn) : null;
  }
  return null;
}

export function replaceOpenTurn(c: Conversation, turn: OpenTurn): Conversation {
  const items = c.items.slice();
  for (let i = items.length - 1; i >= 0; i--) {
    if (items[i].kind === 'assistant') {
      items[i] = turn;
      break;
    }
  }
  return {
    items,
    phase: turn.end === null ? 'running' : 'idle',
    activity: c.activity,
    claudeDaemonHeld: c.claudeDaemonHeld,
  };
}

export function cloneTurn(t: OpenTurn): OpenTurn {
  return {
    ...t,
    segments: t.segments.slice(),
    _blocks: { ...t._blocks },
    _items: { ...t._items },
  };
}

export function closeTurn(open: OpenTurn, end: NonNullable<AssistantTurn['end']>): OpenTurn {
  const next = cloneTurn(open);
  next.thinking = false;
  next._thinkingIndex = null;
  next._items = {};
  // A confirmed interrupt marks every unfinished foreground tool as
  // interrupted. A normal result with an unresolved ordinary item shows
  // "Status unavailable": the tool never produced a result, but the harness
  // did not flag it as failed. Independently tracked tasks (background work,
  // agents) keep their own lifecycle and live outside this list.
  const wasInterrupted = end.state === 'stopped';
  next.segments = next.segments
    .filter((s) => s.kind !== 'pending')
    .map((s) => {
      if (s.kind !== 'tool') return s;
      if (s.state !== 'preparing' && s.state !== 'running') return s;
      if (wasInterrupted) {
        return { ...s, result: 'interrupted', state: 'error' as const };
      }
      return { ...s, result: 'Status unavailable', state: 'error' as const };
    });
  next.end = end;
  return next;
}

export function removePending(t: OpenTurn, requestId: string): OpenTurn {
  const next = cloneTurn(t);
  const si = next.segments.findIndex(
    (s) => s.kind === 'pending' && (s as PendingSegment).requestId === requestId
  );
  if (si >= 0) dropSegment(next, si);
  return next;
}

// resolvePending converts the pending segment for requestId into an
// answered one instead of dropping it, so the question and its recorded
// answer stay in the transcript. Only question pendings convert;
// permission pendings (questions null/empty) drop as before. Idempotent:
// once converted there is no pending left to find.
export function resolvePending(
  t: OpenTurn,
  requestId: string,
  answers?: Record<string, string>
): OpenTurn {
  const next = cloneTurn(t);
  const si = next.segments.findIndex(
    (s) => s.kind === 'pending' && (s as PendingSegment).requestId === requestId
  );
  if (si >= 0) {
    const seg = next.segments[si] as PendingSegment;
    if (seg.questions && seg.questions.length > 0) {
      next.segments[si] = { ...seg, kind: 'answered', answers: answers ?? {} };
    } else {
      dropSegment(next, si);
    }
  }
  return next;
}

export function findLast(
  segs: AssistantTurn['segments'],
  pred: (s: AssistantTurn['segments'][number]) => boolean
): number {
  for (let i = segs.length - 1; i >= 0; i--) if (pred(segs[i])) return i;
  return -1;
}

export function dropSegment(t: OpenTurn, si: number) {
  t.segments.splice(si, 1);
  for (const k of Object.keys(t._blocks)) {
    const v = t._blocks[Number(k)];
    if (v === si) delete t._blocks[Number(k)];
    else if (v > si) t._blocks[Number(k)] = v - 1;
  }
  for (const k of Object.keys(t._items)) {
    const v = t._items[k];
    if (v === si) delete t._items[k];
    else if (v > si) t._items[k] = v - 1;
  }
}

export function contentText(content: unknown): string {
  if (typeof content === 'string') return content;
  if (Array.isArray(content))
    return content
      .filter((b) => b && (b as { type?: string }).type === 'text')
      .map((b) => String((b as { text?: string }).text ?? ''))
      .join('');
  return '';
}

const reducers: Record<ChatProtocol, (c: Conversation, r: ConversationRecord) => Conversation> = {
  'claude-stream-json': applyClaudeRecord,
  'codex-app-server': applyCodexRecord,
  'antigravity-acp': applyAcpRecord,
};

export function reduceRecords(protocol: ChatProtocol, records: ConversationRecord[]): Conversation {
  return applyRecords(protocol, emptyConversation(), records);
}

// applyRecords folds records onto base without mutating it, so a cached
// conversation can serve as the base for a resumed history.
export function applyRecords(
  protocol: ChatProtocol,
  base: Conversation,
  records: ConversationRecord[]
): Conversation {
  return records.reduce((c, r) => applyRecord(protocol, c, r), base);
}

// applyRecord passes the record-level ts into the protocol reducer. The
// inner harness line does not always carry a usable timestamp (Claude
// stream-json events often omit it), so the durable record ts is the
// authoritative source for activity timestamp fields.
export function applyRecord(
  protocol: ChatProtocol,
  c: Conversation,
  r: ConversationRecord
): Conversation {
  if (r.type === 'session') return applySessionEnded(c, r);
  if (r.type === 'user_message_queue') {
    const next = applyUserMessageQueue(c, r.id, r.queued);
    return protocol === 'codex-app-server' ? applyCodexQueueState(next, r.id, r.queued) : next;
  }
  // The protocol reducers accept ConversationRecord as their second
  // argument; the per-record ts is the first field on that type. Both
  // protocols read r.ts for activity timestamps.
  return reducers[protocol](c, r);
}

function applyUserMessageQueue(c: Conversation, id: string, queued: boolean): Conversation {
  let changed = false;
  const items = c.items.map((item) => {
    if (item.kind === 'user') {
      if (item.id !== id || item.queued === queued) return item;
      changed = true;
      return { ...item, queued };
    }
    let segmentChanged = false;
    const segments = item.segments.map((segment) => {
      if (segment.kind !== 'user' || segment.id !== id || segment.queued === queued) return segment;
      changed = true;
      segmentChanged = true;
      return { ...segment, queued };
    });
    return segmentChanged ? { ...item, segments } : item;
  });
  return changed ? { ...c, items } : c;
}

const resolvers: Record<ChatProtocol, (r: ConversationRecord) => string | null> = {
  'claude-stream-json': claudeResolvedRequestId,
  'codex-app-server': codexResolvedRequestId,
  'antigravity-acp': acpResolvedRequestId,
};

// resolvesRequest reports the request id a record resolves, or null. The
// dispatcher parallels reducers[] above; useChatSocket uses it to clear
// per-session answer drafts at the same boundary that removes the card.
export function resolvesRequest(protocol: ChatProtocol, r: ConversationRecord): string | null {
  return resolvers[protocol](r);
}

function applySessionEnded(
  c: Conversation,
  r: Extract<ConversationRecord, { type: 'session' }>
): Conversation {
  if (r.event !== 'ended') return c;
  let cleared: Conversation = {
    ...c,
    items: c.items.map((item) => {
      if (item.kind === 'user') return item.queued ? { ...item, queued: false } : item;
      let changed = false;
      const segments = item.segments.map((segment) => {
        if (segment.kind !== 'user' || !segment.queued) return segment;
        changed = true;
        return { ...segment, queued: false };
      });
      return changed ? { ...item, segments } : item;
    }),
  };
  // Preserve historical outcomes, but the ended process cannot still be working.
  const activity: ActivityState = {
    ...c.activity,
    live: false,
    ...(c.activity.phase ? { phase: null } : {}),
    pendingInput: [],
    operations: Object.fromEntries(
      Object.entries(c.activity.operations).map(([key, op]) =>
        ['preparing', 'running', 'running-background', 'pending-input'].includes(op.lifecycle)
          ? [
              key,
              {
                ...op,
                lifecycle: 'status-unavailable',
                terminalAt: r.ts,
                lastUpdateAt: r.ts,
                latestActivity: 'Session ended before completion was reported',
              },
            ]
          : [key, op]
      )
    ),
  };
  // Preserve terminal outcomes before the next lifetime clears the live table.
  // Already archived turns belong to an earlier process and cannot be updated.
  cleared = {
    ...cleared,
    items: cleared.items.map((item) => {
      if (item.kind !== 'assistant') return item;
      let changed = false;
      const segments = item.segments.map((segment) => {
        if (segment.kind !== 'tool' || segment.endedActivity) return segment;
        const op = operationForTool(activity, segment.id);
        if (!op) return segment;
        changed = true;
        return { ...segment, endedActivity: op };
      });
      return changed ? { ...item, segments } : item;
    }),
  };
  const open = openTurn(cleared);
  if (!open) return { ...cleared, phase: 'idle', activity };
  const next = closeTurn(open, { state: 'stopped' });
  const items = cleared.items.slice();
  for (let i = items.length - 1; i >= 0; i--) {
    if (items[i].kind === 'assistant') {
      items[i] = next;
      break;
    }
  }
  return { items, phase: 'idle', activity };
}
