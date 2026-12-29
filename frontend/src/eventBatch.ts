import type { Session } from "./api.ts";
import type { TranscriptEvent } from "./transcript.ts";
import { checkOver } from "./turnCheck.ts";

// Events reach the window in batches, one per frame (NFR-PERF-001). The engine emits
// one event per token; applying each on its own redraws the whole app for every token
// of every session. The batcher gathers events and hands them over once per frame, in
// the order they came, and the window applies a batch in one update per piece of state.

// FRAME_MS is about one frame at 60 Hz.
export const FRAME_MS = 16;

// urgent says an event is not held back: a request for a decision, the decision, a
// turn's end and a change of status (rare, and what a row says it is waiting for comes
// from it). It carries the events gathered before it, so order is kept.
export function urgent(ev: { type: string }): boolean {
  return ev.type === "permission_requested" || ev.type === "permission_decided" || ev.type === "turn_ended" || ev.type === "session_status";
}

export interface Batcher<T> {
  push(ev: T): void;
  // flush hands over what is held now.
  flush(): void;
  // cancel drops the timer and what is held (the window is going away).
  cancel(): void;
}

export interface Clock {
  set(fn: () => void, ms: number): unknown;
  clear(handle: unknown): void;
}

const realClock: Clock = { set: (fn, ms) => setTimeout(fn, ms), clear: (h) => clearTimeout(h as ReturnType<typeof setTimeout>) };

export function createBatcher<T extends { type: string }>(
  deliver: (batch: T[]) => void,
  opts: { clock?: Clock; ms?: number; urgent?: (ev: T) => boolean } = {},
): Batcher<T> {
  const clock = opts.clock ?? realClock;
  const ms = opts.ms ?? FRAME_MS;
  const isUrgent = opts.urgent ?? urgent;
  let held: T[] = [];
  let timer: unknown = null;
  const flush = () => {
    if (timer !== null) {
      clock.clear(timer);
      timer = null;
    }
    if (held.length === 0) return;
    const batch = held;
    held = [];
    deliver(batch);
  };
  return {
    push(ev) {
      held.push(ev);
      if (isUrgent(ev)) flush();
      else if (timer === null) timer = clock.set(flush, ms);
    },
    flush,
    cancel() {
      if (timer !== null) clock.clear(timer);
      timer = null;
      held = [];
    },
  };
}

// bySession groups a batch by session, each group in arrival order.
export function bySession<T extends { sid: string }>(batch: readonly T[]): Map<string, T[]> {
  const groups = new Map<string, T[]>();
  for (const ev of batch) {
    const g = groups.get(ev.sid);
    if (g) g.push(ev);
    else groups.set(ev.sid, [ev]);
  }
  return groups;
}

// CHUNK_MS is how often a streamed chunk counts as a change of its session's row. It says
// nothing there but when the session was last at work, so the batches between leave the
// list, and with it the app, as they are; the engine's own rows leave chunks out.
const CHUNK_MS = 1000;
const isChunk = (type: string) => type === "agent_message_chunk" || type === "agent_thought_chunk" || type === "user_message_chunk";

function touch(s: Session, ev: TranscriptEvent): Session {
  if (isChunk(ev.type) && Date.parse(ev.ts) - Date.parse(s.updatedAt) < CHUNK_MS) return s;
  const d = (ev.data ?? {}) as Record<string, string>;
  const next = { ...s, lastSeq: Math.max(s.lastSeq, ev.seq), updatedAt: ev.ts };
  if (ev.type === "session_status" && d.status) next.status = d.status as Session["status"];
  if (ev.type === "current_mode_update" && d.currentModeId) next.mode = d.currentModeId;
  if (ev.type === "git_state") next.branch = d.branch ?? "";
  if (ev.type === "model_changed" && d.model) {
    next.model = d.model;
    next.providerId = d.providerId || next.providerId;
  }
  if (ev.type === "session_info_update" && d.title) next.title = d.title;
  if (ev.type === "optimizer_changed") next.optimizer = d.optimizer ?? "";
  if (ev.type === "workflow_changed") next.workflow = (ev.data as { workflow?: string }).workflow ?? "";
  if (ev.type === "tags_changed") next.tags = (ev.data as { tags?: string[] }).tags ?? [];
  if (ev.type === "folders_changed") next.folders = (ev.data as { folders?: string[] }).folders ?? [];
  if (ev.type === "effort_changed") next.effort = d.effort ?? "";
  if (ev.type === "check_changed") next.checkOff = (ev.data as { off?: boolean }).off === true;
  if (ev.type === "config_option_update") next.model = agentModel(ev.data) || next.model;
  return next;
}

// agentModel is the model an external agent says it is on, in its config options' model
// setting, or "": switched through the agent's options, the session is on that one, as
// the engine's row says (issue 093).
export function agentModel(data: unknown): string {
  const options = (data as { configOptions?: { type?: string; category?: string; currentValue?: unknown }[] } | null)?.configOptions ?? [];
  const o = options.find((x) => x.category === "model" && x.type === "select" && typeof x.currentValue === "string");
  return (o?.currentValue as string | undefined) ?? "";
}

// moves says an event moves its session to the front of the sidebar (issue 117): a
// prompt, which starts a turn, the turn's end, the end of the project's check after it
// (HRN-024), and the session starting to wait for the
// user, on a permission request or an agent's question (both permission_requested) or a
// status saying so, an error's among them (an agent that could not start has no turn).
// Nothing else moves a session, streaming least of all, so two sessions at work keep
// their places and a row stays where the pointer is going.
export function moves(ev: { type: string; data?: unknown }): boolean {
  if (ev.type === "turn_started" || ev.type === "turn_ended" || ev.type === "permission_requested") return true;
  const status = (ev.data as { status?: unknown } | null | undefined)?.status;
  if (ev.type === "turn_check") return checkOver(ev.data);
  return ev.type === "session_status" && (status === "waiting_permission" || status === "waiting_input" || status === "error");
}

// foldSessions applies what a batch's events change to the sessions of the list, each
// where it is, and moves a session to the front when an event moves it, the one moved
// last first. Events of a session the list does not hold change nothing. It returns the
// list itself when nothing changed, does not change its input, and passes over the list
// once however long the batch is: a search of the list per event was a frame's work
// growing with tokens times sessions.
export function foldSessions(list: Session[], batch: readonly TranscriptEvent[]): Session[] {
  const index = new Map(list.map((s, i) => [s.id, i]));
  let sessions = list;
  // The sessions moved, in the order of their last moves.
  const moved = new Set<string>();
  for (const ev of batch) {
    const i = index.get(ev.sid);
    if (i === undefined) continue;
    const next = touch(sessions[i], ev);
    if (next !== sessions[i]) {
      if (sessions === list) sessions = [...list];
      sessions[i] = next;
    }
    if (moves(ev)) {
      moved.delete(ev.sid);
      moved.add(ev.sid);
    }
  }
  if (moved.size === 0) return sessions;
  const front = [...moved].reverse().map((sid) => sessions[index.get(sid)!]);
  return [...front, ...sessions.filter((s) => !moved.has(s.id))];
}

// idsOf is the set of the list's session IDs, the same object as before while the list
// holds the same sessions. A fold changes and moves sessions but never adds or removes
// one, so what depends only on which sessions exist, such as pruning the drafts and
// history of deleted ones, runs when a session comes or goes and not with every batch.
export function idsOf(list: readonly { id: string }[], before: ReadonlySet<string>): ReadonlySet<string> {
  if (list.length === before.size && list.every((s) => before.has(s.id))) return before;
  return new Set(list.map((s) => s.id));
}

// REST_MS is how long a subagent of an agent's own that came to rest stays in the window's
// list for nothing: the user may be about to open it.
const REST_MS = 60_000;

// mergeList is the session list after a read from the engine: the read's sessions, each
// unless the window holds a newer state of it (events since), and the sessions created
// after the read was asked for, which it cannot know, as the demo or a session started
// meanwhile. A list without them empties a pane showing one, as if it had been deleted:
// on a slow computer a read asked for before the demo started came back after it.
// The order is the window's (issue 117): the engine lists sessions by their last event,
// which streaming moves, so a session the window lists keeps its place. First come the
// sessions created since the read was asked for, then those the window did not list yet
// (all of them on the first read, else a session started, forked or imported since the
// last one) in the read's order.
// A subagent of an agent's own is in a read only while it works or waits (HRN-025). One the
// read leaves out is at rest, and stays while it is kept, or was at work a moment ago, and
// the session it works for is there.
export function mergeList(old: readonly Session[], read: readonly Session[], askedAt: number, kept: ReadonlySet<string> = new Set()): Session[] {
  const held = new Map(old.map((o) => [o.id, o]));
  const fresh = new Map<string, Session>();
  const unlisted: Session[] = [];
  for (const s of read) {
    const o = held.get(s.id);
    // What holds a session is no event's (GUI-058), so there the read is always the newer.
    if (o) fresh.set(s.id, o.lastSeq <= s.lastSeq ? s : o.heldBy === s.heldBy ? o : { ...o, heldBy: s.heldBy });
    else unlisted.push(s);
  }
  const there = new Set(read.map((s) => s.id));
  const rests = (o: Session) => o.subagent && there.has(o.parentId) && (kept.has(o.id) || Date.parse(o.updatedAt) > askedAt - REST_MS);
  const since: Session[] = [];
  const listed: Session[] = [];
  for (const o of old) {
    const s = fresh.get(o.id);
    if (s) listed.push(s);
    else if (Date.parse(o.createdAt) >= askedAt) since.push(o);
    // An event since the read may have started it again.
    else if (rests(o)) listed.push(o.status === "idle" || Date.parse(o.updatedAt) >= askedAt ? o : { ...o, status: "idle" as Session["status"] });
  }
  return [...since, ...unlisted, ...listed];
}
