import { test } from "node:test";
import assert from "node:assert/strict";
import { bySession, createBatcher, foldSessions, FRAME_MS, idsOf, mergeList, moves, type Clock } from "./eventBatch.ts";
import type { Session } from "./api.ts";
import type { TranscriptEvent } from "./transcript.ts";

const ev = (seq: number, type = "agent_message_chunk", sid = "a", data: unknown = {}): TranscriptEvent => ({ v: 1, seq, ts: "t" + seq, sid, type, data });

function fakeClock() {
  let next = 1;
  const timers = new Map<number, { fn: () => void; at: number }>();
  let now = 0;
  const clock: Clock = {
    set: (fn, ms) => {
      timers.set(next, { fn, at: now + ms });
      return next++;
    },
    clear: (h) => void timers.delete(h as number),
  };
  const advance = (ms: number) => {
    now += ms;
    for (const [id, t] of [...timers]) {
      if (t.at <= now) {
        timers.delete(id);
        t.fn();
      }
    }
  };
  return { clock, advance, pending: () => timers.size };
}

test("a burst of 1,000 chunks is delivered in one batch per frame, in order", () => {
  const f = fakeClock();
  const batches: TranscriptEvent[][] = [];
  const b = createBatcher<TranscriptEvent>((x) => batches.push(x), { clock: f.clock });
  for (let i = 1; i <= 1000; i++) b.push(ev(i));
  assert.equal(batches.length, 0);
  assert.equal(f.pending(), 1);
  f.advance(FRAME_MS);
  assert.equal(batches.length, 1);
  assert.deepEqual(
    batches[0].map((e) => e.seq),
    Array.from({ length: 1000 }, (_, i) => i + 1),
  );
  f.advance(1000);
  assert.equal(batches.length, 1);
});

test("a permission request, a decision, a turn's end and a status change are delivered at once with what came before", () => {
  for (const type of ["permission_requested", "permission_decided", "turn_ended", "session_status"]) {
    const f = fakeClock();
    const batches: TranscriptEvent[][] = [];
    const b = createBatcher<TranscriptEvent>((x) => batches.push(x), { clock: f.clock });
    b.push(ev(1));
    b.push(ev(2, type));
    assert.equal(batches.length, 1, type);
    assert.deepEqual(
      batches[0].map((e) => e.seq),
      [1, 2],
    );
    assert.equal(f.pending(), 0);
  }
});

test("cancel drops what is held", () => {
  const f = fakeClock();
  const batches: TranscriptEvent[][] = [];
  const b = createBatcher<TranscriptEvent>((x) => batches.push(x), { clock: f.clock });
  b.push(ev(1));
  b.cancel();
  f.advance(100);
  assert.equal(batches.length, 0);
});

test("bySession keeps each session's order", () => {
  const g = bySession([ev(1, "x", "a"), ev(1, "x", "b"), ev(2, "x", "a")]);
  assert.deepEqual(
    g.get("a")!.map((e) => e.seq),
    [1, 2],
  );
  assert.deepEqual(
    g.get("b")!.map((e) => e.seq),
    [1],
  );
});

const session = (id: string): Session => ({ id, title: id, lastSeq: 0, status: "idle", updatedAt: "" }) as unknown as Session;

test("foldSessions applies changes in place, passes over unknown sessions and has no side effects", () => {
  const list = [session("a"), session("b"), session("c")];
  const r = foldSessions(list, [ev(1, "session_status", "c", { status: "running" }), ev(1, "x", "zzz"), ev(2, "session_info_update", "b", { title: "B!" }), ev(2, "x", "zzz")]);
  assert.deepEqual(
    r.map((s) => s.id),
    ["a", "b", "c"],
  );
  assert.equal(r[2].status, "running");
  assert.equal(r[1].title, "B!");
  assert.equal(r[1].lastSeq, 2);
  assert.equal(list[2].status, "idle");
  assert.equal(list[1].title, "b");
});

// Issue 117: a session moves in the sidebar at a turn's boundaries only, so rows stay
// still while the user reaches for one.
const streaming = (sid: string, from: number) => [
  ev(from, "agent_message_chunk", sid, { content: { type: "text", text: "Lo" } }),
  ev(from + 1, "agent_thought_chunk", sid),
  ev(from + 2, "tool_call", sid, { toolCallId: "c1", status: "pending" }),
  ev(from + 3, "tool_call_update", sid, { toolCallId: "c1", status: "completed" }),
  ev(from + 4, "usage_update", sid),
  ev(from + 5, "plan", sid),
  ev(from + 6, "git_state", sid, { branch: "main" }),
  ev(from + 7, "session_status", sid, { status: "running" }),
  ev(from + 8, "permission_decided", sid),
  ev(from + 9, "tags_changed", sid, { tags: ["x"] }),
];

test("a session's added folders follow its folders_changed events", () => {
  const list = [session("a")];
  let r = foldSessions(list, [ev(1, "folders_changed", "a", { folders: ["/code/lib", "/code/Shared Stuff"] })]);
  assert.deepEqual(r[0].folders, ["/code/lib", "/code/Shared Stuff"]);
  r = foldSessions(r, [ev(2, "folders_changed", "a", { folders: [] })]);
  assert.deepEqual(r[0].folders, []);
});

test("two sessions streaming at once keep their places", () => {
  const list = [session("a"), session("b"), session("c"), session("d")];
  const c = streaming("c", 1);
  const d = streaming("d", 1);
  const batch = c.flatMap((e, i) => [e, d[i]]);
  const r = foldSessions(list, batch);
  assert.deepEqual(
    r.map((s) => s.id),
    ["a", "b", "c", "d"],
  );
  assert.equal(r[2].lastSeq, 10);
  assert.equal(r[3].branch, "main");
  // Batch after batch, as the frames come.
  let sessions: Session[] = list;
  for (let i = 0; i < 20; i++) sessions = foldSessions(sessions, [...streaming("d", 10 * i + 1), ...streaming("c", 10 * i + 1)]);
  assert.deepEqual(
    sessions.map((s) => s.id),
    ["a", "b", "c", "d"],
  );
});

test("a prompt, a turn's end, a permission request or question and a wait for a reply move a session to the front", () => {
  const moving = [
    ev(1, "turn_started", "c"),
    ev(1, "turn_ended", "c", { stopReason: "end_turn" }),
    ev(1, "permission_requested", "c", { requestId: "r1", toolCallId: "t1" }),
    // An agent's question is a request with a form to fill in (HRN-021).
    ev(1, "permission_requested", "c", { requestId: "q1", requestSchema: { type: "object" } }),
    ev(1, "session_status", "c", { status: "waiting_input" }),
    ev(1, "session_status", "c", { status: "waiting_permission" }),
    // A prompt whose agent could not start ends in an error, with no turn.
    ev(1, "session_status", "c", { status: "error" }),
  ];
  for (const e of moving) {
    assert.equal(moves(e), true, e.type);
    const r = foldSessions([session("a"), session("b"), session("c")], [e]);
    assert.deepEqual(
      r.map((s) => s.id),
      ["c", "a", "b"],
      e.type,
    );
  }
  assert.equal(moves(ev(1, "turn_check", "c", { status: "passed" })), true);
  const still = [ev(1, "turn_check", "c", { status: "running" }), ev(1, "turn_check", "c", { status: "failed", sent: "round" }), ev(1, "session_status", "c", { status: "idle" }), ev(1, "session_status", "c", { status: "queued" }), ev(1, "session_status", "c", { status: "archived" }), ev(1, "session_info_update", "c", { title: "T" }), ev(1, "stuck", "c")];
  for (const e of [...streaming("c", 1), ...still]) {
    assert.equal(moves(e), false, `${e.type} ${JSON.stringify(e.data)}`);
  }
});

test("the session moved last comes first, and what streams after its move does not move it again", () => {
  const list = [session("a"), session("b"), session("c"), session("d")];
  const r = foldSessions(list, [ev(1, "turn_started", "c"), ...streaming("a", 1), ev(1, "turn_ended", "b", { stopReason: "end_turn" }), ...streaming("c", 2)]);
  assert.deepEqual(
    r.map((s) => s.id),
    ["b", "c", "a", "d"],
  );
  // c streams on, a starts a turn: only a moves.
  const next = foldSessions(r, [...streaming("c", 20), ev(20, "turn_started", "a"), ...streaming("c", 30)]);
  assert.deepEqual(
    next.map((s) => s.id),
    ["a", "b", "c", "d"],
  );
});

// countingList is n sessions that count every read of their fields, as a list the size
// of a lived-in sidebar.
function countingList(n: number) {
  const reads = { n: 0 };
  const list = Array.from({ length: n }, (_, i) => new Proxy(session(`s${i}`), { get: (t, k) => (reads.n++, Reflect.get(t, k)) }));
  return { list, reads };
}

// NFR-PERF-001: a list that is the same object draws nothing again.
test("a batch of streamed chunks leaves the list as it is but once a second", () => {
  const chunk = (seq: number, ms: number) => ({ ...ev(seq, "agent_message_chunk", "b"), ts: new Date(1_800_000_000_000 + ms).toISOString() });
  const list = foldSessions([session("a"), session("b")], [chunk(1, 0)]);
  assert.equal(list[1].lastSeq, 1);
  assert.equal(foldSessions(list, [chunk(2, 16), chunk(3, 999)]), list);
  const later = foldSessions(list, [chunk(4, 1000), chunk(5, 1016)]);
  assert.equal(later[1].lastSeq, 4);
  assert.equal(later[0], list[0]);
  // Anything else counts at once, and an unknown session's events change nothing.
  assert.equal(foldSessions(later, [{ ...chunk(6, 1020), type: "tool_call" }])[1].lastSeq, 6);
  assert.equal(foldSessions(later, [ev(1, "turn_started", "zzz")]), later);
});

test("with 3,000 sessions and one streaming, a batch is folded in one pass over the list", () => {
  const { list, reads } = countingList(3000);
  // A frame's worth of tokens for the session listed last, the farthest from the front.
  const batch = Array.from({ length: 200 }, (_, i) => ev(i + 1, "agent_message_chunk", "s2999"));
  const r = foldSessions(list, batch);
  assert.equal(r.at(-1)!.lastSeq, 200);
  // A scan of the list per event read every session's ID 200 times: 600,000 reads.
  assert.ok(reads.n < 4 * list.length, `${reads.n} reads of 3,000 sessions`);
});

test("the set of sessions stays the same object while a fold moves and changes them, and is new when one comes or goes", () => {
  const list = [session("a"), session("b"), session("c")];
  const ids = idsOf(list, new Set());
  assert.deepEqual([...ids].sort(), ["a", "b", "c"]);
  let sessions: Session[] = list;
  for (let i = 0; i < 50; i++) {
    sessions = foldSessions(sessions, [...streaming("b", 10 * i + 1), ev(10 * i + 1, "turn_ended", i % 2 ? "c" : "a")]);
    assert.equal(idsOf(sessions, ids), ids, "a batch alone");
  }
  // Pruning what deleted sessions left runs on a new set: one gone, one come, one gone and another come.
  assert.notEqual(idsOf(sessions.slice(1), ids), ids);
  assert.notEqual(idsOf([...sessions, session("d")], ids), ids);
  assert.notEqual(idsOf([...sessions.slice(1), session("d")], ids), ids);
  assert.deepEqual([...idsOf([...sessions.slice(1), session("d")], ids)].sort(), [...sessions.slice(1).map((s) => s.id), "d"].sort());
});

test("with 3,000 sessions, the set of sessions is checked in one pass and kept", () => {
  const { list, reads } = countingList(3000);
  const ids = idsOf(list, new Set());
  reads.n = 0;
  for (let frame = 0; frame < 60; frame++) assert.equal(idsOf(list, ids), ids);
  assert.ok(reads.n <= 60 * list.length, `${reads.n} reads in 60 frames`);
});

// Issue 093: an external agent's model, switched through its own options, and an effort
// change reach the session list, which the header and the sidebar show.
test("an agent's model option and an effort change reach the session list", () => {
  const options = [
    { type: "select", id: "model", name: "Model", category: "model", currentValue: "agent-large", options: [] },
    { type: "select", id: "effort", name: "Effort", category: "thought_level", currentValue: "high", options: [] },
  ];
  const r = foldSessions([session("a")], [ev(1, "config_option_update", "a", { configOptions: options }), ev(2, "effort_changed", "a", { effort: "low" })]);
  assert.equal(r[0].model, "agent-large");
  assert.equal(r[0].effort, "low");
  // Options naming no model leave the model as it was.
  const kept = foldSessions([{ ...session("b"), model: "profile-model" }], [ev(1, "config_option_update", "b", { configOptions: [options[1]] })]);
  assert.equal(kept[0].model, "profile-model");
});

test("a read session list keeps what the window learned after asking for it", () => {
  const asked = Date.parse("2026-11-20T10:00:00Z");
  const at = (id: string, createdAt: string, lastSeq = 0): Session => ({ ...session(id), createdAt, lastSeq }) as unknown as Session;
  const old = [
    // Started while the read was on its way, as the demo is: the read cannot know it.
    at("demo", "2026-11-20T10:00:01Z", 3),
    // Moved on by events since the read was made.
    at("a", "2026-11-19T09:00:00Z", 9),
    // Deleted before the read: the read is right to leave it out.
    at("gone", "2026-11-19T09:00:00Z"),
  ];
  const read = [at("a", "2026-11-19T09:00:00Z", 4), at("b", "2026-11-18T09:00:00Z")];
  const got = mergeList(old, read, asked);
  // b is new to the window, so it comes before what the window listed (issue 117).
  assert.deepEqual(
    got.map((s) => s.id),
    ["demo", "b", "a"],
  );
  assert.equal(got[2].lastSeq, 9);
});

test("a read says what holds a session, whatever events came since (GUI-058)", () => {
  const at = (lastSeq: number, heldBy?: string): Session => ({ ...session("a"), createdAt: "2026-11-19T09:00:00Z", lastSeq, heldBy }) as unknown as Session;
  const [s] = mergeList([at(9, "sandbox")], [at(4, "outside")], Date.now());
  assert.deepEqual([s.lastSeq, s.heldBy], [9, "outside"]);
  const old = at(9, "sandbox");
  assert.equal(mergeList([old], [at(4, "sandbox")], Date.now())[0], old);
});

// Issue 117: the engine lists sessions by their last event, which streaming moves; a read
// must not move rows the window keeps still.
test("a read keeps the window's order, and puts the sessions it did not list first", () => {
  const asked = Date.parse("2026-11-20T10:00:00Z");
  const at = (id: string, lastSeq = 0): Session => ({ ...session(id), createdAt: "2026-11-19T09:00:00Z", lastSeq }) as unknown as Session;
  // The first read is taken as it is.
  assert.deepEqual(
    mergeList([], [at("c"), at("b"), at("a")], asked).map((s) => s.id),
    ["c", "b", "a"],
  );
  // c and b streamed since and lead the engine's list; the window has a first, from its turn's end.
  const old = [at("a", 5), at("b", 5), at("c", 5)];
  const kept = mergeList(old, [at("c", 9), at("b", 8), at("a", 5)], asked);
  assert.deepEqual(
    kept.map((s) => s.id),
    ["a", "b", "c"],
  );
  assert.equal(kept[2].lastSeq, 9);
  // Sessions started or imported since the last read come first, in the read's order, wherever
  // the engine has them; a deleted one (b) goes.
  const got = mergeList(old, [at("new"), at("c", 9), at("imported"), at("a", 5)], asked);
  assert.deepEqual(
    got.map((s) => s.id),
    ["new", "imported", "a", "c"],
  );
});

// HRN-025: the engine lists a subagent of an agent's own only while it works or waits.
test("an own subagent a read leaves out is at rest, and stays while it is kept or was at work a moment ago", () => {
  const asked = Date.parse("2026-12-29T10:00:00Z");
  const ago = (seconds: number) => new Date(asked - seconds * 1000).toISOString();
  const sub = (id: string, quiet: number, more: Partial<Session> = {}): Session =>
    ({ ...session(id), createdAt: ago(3600), updatedAt: ago(quiet), parentId: "lead", subagent: true, status: "running", lastSeq: 1, ...more }) as unknown as Session;
  const lead = { ...session("lead"), createdAt: ago(3600), lastSeq: 1 } as unknown as Session;
  const old = [lead, sub("kept", 3000), sub("just", 10), sub("long", 3000), sub("again", -1), sub("orphan", 10, { parentId: "gone" }), sub("helper", 10, { subagent: false }), sub("rested", 10, { status: "idle" as Session["status"] })];
  const got = mergeList(old, [lead], asked, new Set(["kept"]));
  assert.deepEqual(
    got.map((s) => [s.id, s.status]),
    [
      ["lead", lead.status],
      ["kept", "idle"],
      ["just", "idle"],
      // An event after the read was asked for: it was started again.
      ["again", "running"],
      ["rested", "idle"],
    ],
  );
  assert.equal(got[4], old[7]);
  // One in the read is as the read says, like any session.
  assert.deepEqual(
    mergeList(old, [sub("long", 0, { lastSeq: 9 }), lead], asked).find((s) => s.id === "long")?.lastSeq,
    9,
  );
});

test("a read of 3,000 sessions is merged in one pass over each list", () => {
  const n = 3000;
  const reads = { n: 0 };
  const counted = (s: Session) => new Proxy(s, { get: (t, k) => (reads.n++, Reflect.get(t, k)) });
  const old = Array.from({ length: n }, (_, i) => counted({ ...session(`s${i}`), createdAt: "2026-11-19T09:00:00Z", lastSeq: 2 } as unknown as Session));
  const read = Array.from({ length: n }, (_, i) => counted({ ...session(`s${n - 1 - i}`), createdAt: "2026-11-19T09:00:00Z", lastSeq: 1 } as unknown as Session));
  const got = mergeList(old, read, Date.parse("2026-11-20T10:00:00Z"));
  assert.equal(got.length, n);
  assert.equal(got[0].id, "s0");
  // A search of the window's list for each session read is 4.5 million reads.
  assert.ok(reads.n < 10 * n, `${reads.n} reads`);
});
