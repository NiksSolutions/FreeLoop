import { test } from "node:test";
import assert from "node:assert/strict";
import { digitShortcut, OWN_SHOWN, placeOfDigit, sidebarView, type OwnSubagents, type SidebarChoices } from "./sidebar.ts";
import { foldSessions } from "./eventBatch.ts";
import { NO_FILTER } from "./filters.ts";
import type { ProjectInfo, Session } from "./api.ts";
import type { TranscriptEvent } from "./transcript.ts";

const TODAY = "2026-12-06T09:00:00Z";
const ses = (id: string, more: Partial<Session> = {}): Session =>
  ({ id, title: id, status: "idle", projectId: "p1", projectRoot: "/code/one", parentId: "", tags: [], harnessId: "", lastSeq: 0, updatedAt: TODAY, ...more }) as unknown as Session;
const project = (id: string, name: string, root: string): ProjectInfo => ({ id, name, root, trusted: true }) as unknown as ProjectInfo;
const PROJECTS = [project("p1", "One", "/code/one"), project("p2", "Two", "/code/two")];
const choices = (more: Partial<SidebarChoices> = {}): SidebarChoices => ({ projects: PROJECTS, filter: NO_FILTER, showArchived: false, groupBy: "project", collapsed: [], now: new Date(TODAY), ...more });
const ids = (list: readonly { id: string }[]) => list.map((s) => s.id);
const ev = (seq: number, type: string, sid: string, data: unknown = {}): TranscriptEvent => ({ v: 1, seq, ts: TODAY, sid, type, data });

test("sessions are grouped under their projects in the list's order, by folder before projects existed", () => {
  const view = sidebarView([ses("a", { projectId: "p2", projectRoot: "/code/two" }), ses("b"), ses("old", { projectId: "", projectRoot: "/code/legacy" }), ses("c", { projectId: "p2", projectRoot: "/code/two" })], choices());
  assert.deepEqual(
    view.groups.map((g) => [g.key, g.name, ids(g.sessions)]),
    [
      ["p2", "Two", ["a", "c"]],
      ["p1", "One", ["b"]],
      ["/code/legacy", "legacy", ["old"]],
    ],
  );
  assert.equal(view.project("p2")?.name, "Two");
  assert.equal(view.project(""), undefined);
});

test("subagents are listed under the session that started them, the archived ones only with the archived", () => {
  const list = [ses("parent"), ses("child1", { parentId: "parent" }), ses("other"), ses("child2", { parentId: "parent", status: "archived" }), ses("gone", { status: "archived" })];
  const view = sidebarView(list, choices());
  assert.deepEqual(ids(view.listable), ["parent", "other"]);
  assert.deepEqual(ids(view.subagents("parent")), ["child1"]);
  assert.deepEqual(view.subagents("other"), []);
  const archived = sidebarView(list, choices({ showArchived: true }));
  assert.deepEqual(ids(archived.listable), ["gone"]);
  assert.deepEqual(ids(archived.subagents("parent")), ["child1", "child2"]);
});

test("⌘1 to ⌘9 open the sessions shown, top to bottom, and skip a collapsed project's", () => {
  const list = [...Array.from({ length: 6 }, (_, i) => ses(`two${i}`, { projectId: "p2", projectRoot: "/code/two" })), ...Array.from({ length: 6 }, (_, i) => ses(`one${i}`))];
  const view = sidebarView(list, choices());
  assert.deepEqual(ids(view.shown), ids(list));
  const keys = list.map((s) => digitShortcut(view.places.get(s.id)));
  assert.deepEqual(keys, ["Meta+1", "Meta+2", "Meta+3", "Meta+4", "Meta+5", "Meta+6", "Meta+7", "Meta+8", "Meta+9", undefined, undefined, undefined]);
  // The key a row names opens that row.
  for (const s of view.shown.slice(0, 9)) assert.equal(view.shown[placeOfDigit(digitShortcut(view.places.get(s.id))!.slice("Meta+".length))], s);
  // Collapsed, Two's rows are hidden and have no key; One's take ⌘1 to ⌘6.
  const collapsed = sidebarView(list, choices({ collapsed: ["p2"] }));
  assert.equal(collapsed.isCollapsed("p2"), true);
  assert.deepEqual(ids(collapsed.shown), ["one0", "one1", "one2", "one3", "one4", "one5"]);
  assert.equal(digitShortcut(collapsed.places.get("two0")), undefined);
  assert.equal(digitShortcut(collapsed.places.get("one0")), "Meta+1");
  // A search or filter shows what it found, in collapsed projects too.
  const found = sidebarView(list, choices({ collapsed: ["p2"], filter: { ...NO_FILTER, query: "two" } }));
  assert.equal(found.isCollapsed("p2"), false);
  assert.deepEqual(ids(found.shown), ["two0", "two1", "two2", "two3", "two4", "two5"]);
});

test("a digit key names a place, and only 1 to 9 do", () => {
  assert.deepEqual(["1", "2", "9"].map(placeOfDigit), [0, 1, 8]);
  for (const key of ["0", "10", "a", "", "Digit1", "!"]) assert.equal(placeOfDigit(key), -1, key);
  assert.equal(digitShortcut(undefined), undefined);
  assert.equal(digitShortcut(-1), undefined);
  assert.equal(digitShortcut(9), undefined);
});

// Issue 117: the order follows a turn's boundaries, and the keys follow the order.
test("the digit keys open the same sessions while sessions stream, and follow a turn's end", () => {
  let list = [ses("a"), ses("b"), ses("c", { projectId: "p2", projectRoot: "/code/two" }), ses("d")];
  const opens = () => {
    const view = sidebarView(list, choices());
    return ["1", "2", "3", "4"].map((k) => view.shown[placeOfDigit(k)].id);
  };
  // Grouped by project: One (a, b, d), then Two (c).
  assert.deepEqual(opens(), ["a", "b", "d", "c"]);
  for (let i = 1; i <= 30; i++) list = foldSessions(list, [ev(i, "agent_message_chunk", "d"), ev(i, "tool_call", "c"), ev(i, "usage_update", "b")]);
  assert.deepEqual(opens(), ["a", "b", "d", "c"]);
  // c's turn ends: its project comes first, and ⌘1 opens it.
  list = foldSessions(list, [ev(31, "turn_ended", "c", { stopReason: "end_turn" })]);
  assert.deepEqual(opens(), ["c", "a", "b", "d"]);
  // d asks for a permission: it leads its project.
  list = foldSessions(list, [ev(31, "permission_requested", "d", { requestId: "r" })]);
  assert.deepEqual(opens(), ["d", "a", "b", "c"]);
  // By date, the same order within the day.
  const byDate = sidebarView(list, choices({ groupBy: "date" }));
  assert.deepEqual(ids(byDate.shown), ["d", "c", "a", "b"]);
});

// With 3,000 sessions, a scan of the list per row (a row's subagents, its place for ⌘1 to
// ⌘9) was some nine million reads a frame while one session streamed.
for (const groupBy of ["project", "date"] as const) {
  test(`with 3,000 sessions and one streaming, a frame's sidebar work is a pass over the list, not one per row (by ${groupBy})`, () => {
    const n = 3000;
    const reads = { n: 0 };
    const projects = Array.from({ length: 60 }, (_, i) => project(`p${i}`, `P${i}`, `/code/p${i}`));
    let list: Session[] = Array.from({ length: n }, (_, i) => {
      const s = ses(`s${i}`, { projectId: `p${i % 60}`, projectRoot: `/code/p${i % 60}`, parentId: i % 10 === 9 ? `s${i - 1}` : "" });
      return new Proxy(s, { get: (t, k) => (reads.n++, Reflect.get(t, k)) });
    });
    const c = choices({ projects, groupBy, collapsed: ["p3", "p7"] });
    const frame = (seq: number) => {
      list = foldSessions(list, Array.from({ length: 50 }, (_, i) => ev(seq * 50 + i, "agent_message_chunk", "s2998")));
      const view = sidebarView(list, c);
      // What each row asks while it is drawn.
      for (const g of view.groups) {
        for (const s of g.sessions) {
          digitShortcut(view.places.get(s.id));
          view.project(s.projectId);
          for (const child of view.subagents(s.id)) void child.status;
        }
      }
      return view;
    };
    frame(0);
    reads.n = 0;
    const view = frame(1);
    assert.equal(view.listable.length, n - n / 10);
    assert.ok(reads.n < 30 * n, `${reads.n} reads of ${n} sessions in a frame`);
  });
}

// HRN-023: a session's row says when one of its helpers waits for the user.
test("a session's row knows a helper of it waits for the user", () => {
  const v = sidebarView(
    [ses("lead"), ses("h1", { status: "running", parentId: "lead" }), ses("h2", { status: "waiting_permission", parentId: "lead" }), ses("other"), ses("h3", { status: "idle", parentId: "other" })],
    choices(),
  );
  assert.equal(v.helperWaiting("lead"), true);
  assert.equal(v.helperWaiting("other"), false);
  assert.equal(v.helperWaiting("none"), false);
});

// HRN-025: the subagents an agent starts by itself.
const own = (id: string, status: string, started = 0, parentId = "lead") =>
  ses(id, { parentId, subagent: true, status: status as Session["status"], createdAt: new Date(Date.parse(TODAY) + started * 1000).toISOString() });
const listing = (more: Partial<OwnSubagents> = {}) => choices({ own: { kept: new Set(), held: null, all: new Set(), ...more } });

test("an agent's own subagents are listed while they work or wait, after the helpers and in the order started", () => {
  const list = [own("third", "waiting_permission", 3), own("first", "running", 1), ses("lead"), ses("helper", { parentId: "lead" }), own("done", "idle", 0), own("second", "running", 2)];
  const v = sidebarView(list, listing());
  assert.deepEqual(ids(v.listable), ["lead"]);
  assert.deepEqual(ids(v.subagents("lead")), ["helper", "first", "second", "third"]);
  assert.deepEqual([...v.own].sort(), ["first", "second", "third"]);
  // What one asks, its session waits for itself.
  assert.equal(v.helperWaiting("lead"), false);
  // One at rest stays while it is on the screen or its row has the keyboard.
  assert.deepEqual(ids(sidebarView(list, listing({ kept: new Set(["done"]) })).subagents("lead")), ["helper", "done", "first", "second", "third"]);
});

test("under a moving pointer no own subagent's row comes or goes", () => {
  const before = sidebarView([ses("lead"), own("a", "running", 1), own("b", "running", 2)], listing());
  const later = [ses("lead"), own("a", "idle", 1), own("b", "running", 2), own("c", "running", 3)];
  const held = listing({ held: before.own });
  assert.deepEqual(ids(sidebarView(later, held).subagents("lead")), ["a", "b"]);
  assert.deepEqual(ids(sidebarView(later, listing()).subagents("lead")), ["b", "c"]);
  // One the user opens meanwhile, as from the conversation, is listed.
  assert.deepEqual(ids(sidebarView(later, listing({ held: before.own, kept: new Set(["c"]) })).subagents("lead")), ["a", "b", "c"]);
});

test("of many own subagents the first few are listed, and those that wait or are kept", () => {
  const many = (n: number) => Array.from({ length: n }, (_, i) => own(`s${i}`, i === 8 ? "waiting_permission" : "running", i));
  const rows = (n: number, more: Partial<OwnSubagents> = {}) => {
    const v = sidebarView([ses("lead"), ...many(n)], listing(more));
    return [ids(v.subagents("lead")).join(" "), v.moreOwn("lead")];
  };
  assert.equal(OWN_SHOWN, 5);
  assert.deepEqual(rows(5), ["s0 s1 s2 s3 s4", 0]);
  // A line for the one left out would be as long as its own.
  assert.deepEqual(rows(6), ["s0 s1 s2 s3 s4 s5", 0]);
  assert.deepEqual(rows(7), ["s0 s1 s2 s3 s4", 2]);
  assert.deepEqual(rows(10), ["s0 s1 s2 s3 s8", 5]);
  assert.deepEqual(rows(10, { kept: new Set(["s6", "s7"]) }), ["s0 s1 s6 s7 s8", 5]);
  assert.deepEqual(rows(10, { kept: new Set(["s4", "s5", "s6", "s7", "s9"]) }), ["s4 s5 s6 s7 s8 s9", 4]);
  // All of them, once the user asks; how many there are beyond the first stays known, to go back.
  assert.deepEqual(rows(7, { all: new Set(["lead"]) }), ["s0 s1 s2 s3 s4 s5 s6", 2]);
  assert.deepEqual(rows(7, { all: new Set(["other"]) }), ["s0 s1 s2 s3 s4", 2]);
});

test("a row's bar has its project's colour, and joins the row above only when that is the same project's", () => {
  const two = { projectId: "p2", projectRoot: "/code/two" };
  const list = [ses("a"), ses("b"), ses("c", two), ses("d", two), ses("helper", { parentId: "c" }), ses("old", { projectId: "", projectRoot: "/code/legacy" })];
  const view = sidebarView(list, choices({ groupBy: "date" }));
  const [a, b, c, d, , old] = list;
  assert.equal(view.projectSlot(a), view.projectSlot(b));
  assert.equal(new Set([a, c, old].map(view.projectSlot)).size, 3);
  assert.ok([a, c, old].every((s) => view.projectSlot(s) >= 1));
  assert.equal(view.barJoins(undefined, a), false);
  assert.equal(view.barJoins(a, b), true);
  assert.equal(view.barJoins(b, c), false);
  // c's helper is listed between them.
  assert.equal(view.barJoins(c, d), false);
  // A filter changes no colour.
  const filtered = sidebarView(list, choices({ groupBy: "date", filter: { ...NO_FILTER, query: "legacy" } }));
  assert.equal(filtered.projectSlot(old), view.projectSlot(old));
});
