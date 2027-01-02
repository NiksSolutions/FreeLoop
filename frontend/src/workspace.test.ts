import { test } from "node:test";
import assert from "node:assert/strict";
import { afterDelete, ARRANGEMENTS, arrangementOf, columns, comeBack, paneScreen, withoutFailed, chooseLayout, closePane, cycle, focusPane, forget, gone, movePane, openFrom, openIn, placeIn, restore, setLayout, SINGLE, stableOrder, swapPanes, tabbed, type WorkspaceState, USAGE_PANE, isSession } from "./workspace.ts";

const w = (layout: 1 | 2 | 3 | 4, panes: (string | null)[], active = 0): WorkspaceState => ({ layout, panes, active });
// three is three panes as columns side by side.
const three = (panes: (string | null)[], active = 0): WorkspaceState => ({ layout: 3, panes, active, threeColumns: true });

test("three panes stand as columns or as one beside two stacked, whichever was chosen", () => {
  assert.deepEqual(ARRANGEMENTS, [1, 2, 3, "columns", 4]);
  assert.deepEqual(ARRANGEMENTS.map((a) => columns(chooseLayout(SINGLE, a))), [1, 2, 2, 3, 2]);
  for (const a of ARRANGEMENTS) assert.equal(arrangementOf(chooseLayout(SINGLE, a)), a);
  // From one session: two empty columns, the first of them next to be filled.
  assert.deepEqual(chooseLayout(w(1, ["a"]), "columns"), three(["a", null, null], 1));
  // From the other three: the same sessions in the same order, and the same one active.
  assert.deepEqual(chooseLayout(w(3, ["a", "b", "c"], 2), "columns"), three(["a", "b", "c"], 2));
  assert.equal(arrangementOf(chooseLayout(three(["a", "b", "c"], 2), 3)), 3);
  assert.deepEqual(chooseLayout(three(["a", "b", "c"], 2), 3).panes, ["a", "b", "c"]);
  // From four, the active one first, as in any smaller layout.
  assert.deepEqual(chooseLayout(w(4, ["a", "b", "c", "d"], 3), "columns"), three(["d", "a", "b"], 0));
});

test("three columns come back after a pane was closed or added", () => {
  const two = closePane(three(["a", "b", "c"], 1), 1);
  assert.equal(columns(two), 2);
  assert.equal(arrangementOf(two), 2);
  assert.deepEqual(openIn(two, "d", "new"), three(["a", "c", "d"], 2));
  const four = openIn(three(["a", "b", "c"]), "d", "new");
  assert.equal(arrangementOf(four), 4);
  assert.equal(arrangementOf(closePane(four, 3)), "columns");
  // Opening, dropping and swapping sessions leave the columns as they are.
  assert.deepEqual(placeIn(three(["a", null, "c"]), "b", 1), three(["a", "b", "c"], 1));
  assert.deepEqual(swapPanes(three(["a", "b", "c"]), 0, 2), three(["c", "b", "a"], 2));
  assert.deepEqual(forget(three(["a", "b", "c"]), (s) => s !== "b"), three(["a", null, "c"]));
  assert.deepEqual(withoutFailed(three(["a", "b", "c"]), new Set(["c"])), three(["a", "b", null]));
});

test("saved columns are restored, and only when the file says so", () => {
  assert.deepEqual(restore({ layout: 3, panes: ["a", "b", "c"], active: 1, threeColumns: true }), three(["a", "b", "c"], 1));
  // Saved by a version without them, or edited by hand.
  assert.deepEqual(restore({ layout: 3, panes: ["a", "b", "c"], active: 1 }), w(3, ["a", "b", "c"], 1));
  assert.deepEqual(restore({ layout: 3, panes: ["a", "b", "c"], active: 1, threeColumns: "no" }), w(3, ["a", "b", "c"], 1));
});

test("three columns need less room each before they turn into tabs", () => {
  // Beside the sidebar in the window the app opens with, 1200 px wide.
  assert.equal(tabbed(three(["a", "b", "c"]), 936), false);
  assert.equal(tabbed(three(["a", "b", "c"]), 899), true);
  assert.equal(tabbed(w(3, ["a", "b", "c"]), 839), true);
  assert.equal(tabbed(w(3, ["a", "b", "c"]), 840), false);
});

test("moving between three columns goes along the row and wraps around", () => {
  const at = (active: number, d: "left" | "right" | "up" | "down") => movePane(three(["a", "b", "c"], active), d, false).active;
  assert.deepEqual([at(0, "right"), at(1, "right"), at(2, "right")], [1, 2, 0]);
  assert.deepEqual([at(0, "left"), at(1, "left"), at(2, "left")], [2, 0, 1]);
  assert.deepEqual([at(1, "up"), at(1, "down")], [1, 1]);
});

test("a session opens in the active pane, or where it already is", () => {
  assert.deepEqual(openIn(SINGLE, "a", "active"), w(1, ["a"]));
  assert.deepEqual(openIn(w(2, ["a", "b"], 0), "b", "active"), w(2, ["a", "b"], 1));
  assert.deepEqual(openIn(w(2, ["a", "b"], 1), "c", "active"), w(2, ["a", "c"], 1));
});

test("a new pane is the first empty one, or one more, up to four", () => {
  assert.deepEqual(openIn(w(2, ["a", null]), "b", "new"), w(2, ["a", "b"], 1));
  assert.deepEqual(openIn(w(1, ["a"]), "b", "new"), w(2, ["a", "b"], 1));
  assert.deepEqual(openIn(w(3, ["a", "b", "c"], 0), "d", "new"), w(4, ["a", "b", "c", "d"], 3));
  // All four full: the active pane takes it.
  assert.deepEqual(openIn(w(4, ["a", "b", "c", "d"], 2), "e", "new"), w(4, ["a", "b", "e", "d"], 2));
});

test("a fork or hand-off opens in the pane it was started from, wherever the user is by then (issue 118)", () => {
  // Started in pane 0; the user moved to pane 1 while it was made.
  assert.deepEqual(openFrom(w(2, ["a", "b"], 1), "a2", "a"), w(2, ["a2", "b"], 0));
  assert.deepEqual(openFrom(w(4, ["a", "b", "c", null], 3), "b2", "b"), w(4, ["a", "b2", "c", null], 1));
  // Still there.
  assert.deepEqual(openFrom(w(2, ["a", "b"], 0), "a2", "a"), w(2, ["a2", "b"], 0));
  // That pane shows another session by now, or was closed: the active pane takes it.
  assert.deepEqual(openFrom(w(2, ["c", "b"], 1), "a2", "a"), w(2, ["c", "a2"], 1));
  assert.deepEqual(openFrom(SINGLE, "a2", "a"), w(1, ["a2"]));
  // Shown already: where it is.
  assert.deepEqual(openFrom(w(2, ["a", "a2"], 0), "a2", "a"), w(2, ["a", "a2"], 1));
});

test("shrinking keeps the active session first and drops the rest in order", () => {
  assert.deepEqual(setLayout(w(4, ["a", "b", "c", "d"], 2), 2), w(2, ["c", "a"], 0));
  assert.deepEqual(setLayout(w(3, [null, "b", null], 0), 1), w(1, ["b"], 0));
  assert.deepEqual(setLayout(w(1, ["a"]), 3), w(3, ["a", null, null], 0));
});

test("dropping a session on a pane moves it there", () => {
  assert.deepEqual(placeIn(w(2, ["a", "b"], 0), "a", 1), w(2, [null, "a"], 1));
  assert.deepEqual(placeIn(w(2, ["a", null], 0), "c", 1), w(2, ["a", "c"], 1));
  assert.deepEqual(placeIn(w(2, ["a", null]), "c", 5), w(2, ["a", null]));
});

test("closing a pane removes it; the last one is emptied", () => {
  assert.deepEqual(closePane(w(3, ["a", "b", "c"], 2), 0), w(2, ["b", "c"], 1));
  assert.deepEqual(closePane(w(2, ["a", "b"], 1), 1), w(1, ["a"], 0));
  assert.deepEqual(closePane(w(1, ["a"]), 0), w(1, [null]));
});

test("moving between panes wraps around", () => {
  assert.equal(cycle(w(4, ["a", "b", "c", "d"], 3), 1).active, 0);
  assert.equal(cycle(w(4, ["a", "b", "c", "d"], 0), -1).active, 3);
  assert.equal(focusPane(w(2, ["a", "b"]), 1).active, 1);
  assert.equal(focusPane(w(2, ["a", "b"]), 7).active, 0);
});

test("deleted sessions leave their panes empty", () => {
  assert.deepEqual(forget(w(2, ["a", "b"]), (s) => s !== "b"), w(2, ["a", null]));
});

test("a session deleted from the sidebar leaves the page the user is on (issue 157)", () => {
  const left = w(1, [null]);
  // On the panes, what is left in them shows, or the start when that is nothing.
  assert.deepEqual(afterDelete({ kind: "session", id: "a" }, left), { kind: "none" });
  assert.deepEqual(afterDelete({ kind: "session", id: "b" }, w(2, ["a", null])), { kind: "session", id: "a" });
  assert.deepEqual(afterDelete({ kind: "session", id: "b" }, w(2, ["a", null], 1)), { kind: "session", id: "" });
  assert.deepEqual(paneScreen(w(1, [USAGE_PANE])), { kind: "session", id: "" });
  // Settings, the Board or a new session's form stay as they are.
  const page = { kind: "appearance" };
  assert.equal(afterDelete(page, left), page);
  const form = { kind: "new", root: "/projects/shop" };
  assert.equal(afterDelete(form, w(2, ["a", null])), form);
});

test("a saved workspace is checked before use", () => {
  assert.deepEqual(restore({ layout: 2, panes: ["a", "a", "b"], active: 9 }), w(2, ["a", null], 1));
  assert.deepEqual(restore({ layout: 7, panes: [] }), SINGLE);
  assert.deepEqual(restore(null), SINGLE);
});

test("narrow windows turn the panes into tabs", () => {
  assert.equal(tabbed(w(2, ["a", "b"]), 700), true);
  assert.equal(tabbed(w(2, ["a", "b"]), 1000), false);
  assert.equal(tabbed(w(1, ["a"]), 300), false);
});

test("a pane added with the layout control is the one the next session goes into", () => {
  assert.deepEqual(chooseLayout(w(1, ["a"]), 2), w(2, ["a", null], 1));
  assert.deepEqual(chooseLayout(w(2, ["a", null], 0), 3), w(3, ["a", null, null], 1));
  assert.deepEqual(chooseLayout(w(3, ["a", "b", "c"], 2), 2), w(2, ["c", "a"], 0));
  assert.deepEqual(openIn(chooseLayout(w(1, ["a"]), 2), "b", "active"), w(2, ["a", "b"], 1));
});

test("a pane can hold live usage, which no session list clears (GUI-023)", () => {
  const one = openIn({ layout: 1, panes: ["a"], active: 0 }, USAGE_PANE, "new");
  assert.deepEqual(one.panes, ["a", USAGE_PANE]);
  assert.equal(one.active, 1);
  assert.deepEqual(forget(one, () => false).panes, [null, USAGE_PANE]);
  assert.deepEqual(restore({ layout: 2, panes: ["a", USAGE_PANE], active: 1 }).panes, ["a", USAGE_PANE]);
  // Opened again, it goes where it already is.
  assert.equal(openIn({ ...one, active: 0 }, USAGE_PANE, "new").active, 1);
  assert.equal(isSession(USAGE_PANE), false);
  assert.equal(isSession(null), false);
  assert.equal(isSession("ses_1"), true);
});

test("dragging a pane onto another swaps them, and the dragged one stays active", () => {
  assert.deepEqual(swapPanes(w(2, ["a", "b"], 0), 0, 1), w(2, ["b", "a"], 1));
  assert.deepEqual(swapPanes(w(4, ["a", "b", "c", "d"], 3), 3, 0), w(4, ["d", "b", "c", "a"], 0));
  assert.deepEqual(swapPanes(w(3, ["a", null, USAGE_PANE], 2), 2, 1), w(3, ["a", USAGE_PANE, null], 1));
  // Onto itself, or from a pane that is gone, nothing changes.
  const same = w(2, ["a", "b"], 0);
  assert.equal(swapPanes(same, 1, 1), same);
  assert.equal(swapPanes(same, -1, 1), same);
  assert.equal(swapPanes(same, 0, 2), same);
});

test("panes keep the order they appeared in, whatever they show on screen", () => {
  assert.deepEqual(stableOrder([], ["a", "b"]), ["a", "b"]);
  assert.deepEqual(stableOrder(["a", "b"], ["b", "a"]), ["a", "b"]);
  assert.deepEqual(stableOrder(["a", "b", "c"], ["c", "d", "a"]), ["a", "c", "d"]);
});

test("moving between panes follows the layout on screen and wraps around", () => {
  const at = (layout: 1 | 2 | 3 | 4, active: number, d: "left" | "right" | "up" | "down", tabs = false) =>
    movePane(w(layout, Array.from({ length: layout }, (_, i) => `s${i}`), active), d, tabs).active;
  // Two side by side.
  assert.equal(at(2, 0, "right"), 1);
  assert.equal(at(2, 1, "right"), 0);
  assert.equal(at(2, 0, "left"), 1);
  assert.equal(at(2, 0, "up"), 0);
  assert.equal(at(2, 1, "down"), 1);
  // One full height on the left, two stacked on the right.
  assert.equal(at(3, 0, "right"), 1);
  assert.equal(at(3, 2, "left"), 0);
  assert.equal(at(3, 1, "down"), 2);
  assert.equal(at(3, 2, "down"), 1);
  assert.equal(at(3, 0, "down"), 0);
  // A grid.
  assert.equal(at(4, 0, "right"), 1);
  assert.equal(at(4, 3, "left"), 2);
  assert.equal(at(4, 1, "down"), 3);
  assert.equal(at(4, 3, "down"), 1);
  assert.equal(at(4, 2, "up"), 0);
  // One pane has nowhere to go, and tabs stand in a row.
  assert.equal(at(1, 0, "right"), 0);
  assert.equal(at(4, 3, "right", true), 0);
  assert.equal(at(4, 0, "left", true), 3);
  assert.equal(at(4, 1, "down", true), 1);
});

test("a pane that failed is left out of what is saved, the rest kept in place", () => {
  const work = w(2, ["a", "b"], 1);
  assert.deepEqual(withoutFailed(work, new Set(["b"])), w(2, ["a", null], 1));
  assert.deepEqual(withoutFailed(work, new Set(["x"])), work);
  assert.equal(withoutFailed(work, new Set()), work);
  assert.deepEqual(withoutFailed(w(2, [USAGE_PANE, "b"]), new Set([USAGE_PANE])), w(2, [null, "b"]));
});

test("a pane is emptied only for a session its own list no longer holds", () => {
  const exists = (list: string[]) => (sid: string) => list.includes(sid);
  const listed = exists(["a", "b", "work30"]);
  // Deleted: the list of the same moment does not hold it.
  assert.deepEqual(gone(w(2, ["a", "b"]), exists(["a"]), listed), ["b"]);
  assert.deepEqual(gone(w(2, ["a", USAGE_PANE]), exists([]), listed), ["a"]);
  // The demo on a slow computer: a render whose list did not hold the demo yet asks for
  // its panes to be checked; meanwhile the demo is put in the pane. Only what that
  // render's own panes held is taken out, so the demo stays.
  const before = w(1, ["work30"]);
  const missing = gone(before, exists(["work30"]), listed);
  const now = openIn(before, "demo", "active");
  assert.deepEqual(forget(now, (sid) => !missing.includes(sid)).panes, ["demo"]);
  // A fork opens in its pane before the list holds it; the pane kept the session the
  // list had never held only until the render with the two, which emptied it for good
  // (check-app, 2026-11-30). A session never listed is not one deleted.
  const forked = openIn(w(1, ["a"]), "fork", "active");
  assert.deepEqual(gone(forked, exists(["a"]), listed), []);
  // Once listed, and then deleted, it goes.
  assert.deepEqual(gone(forked, exists(["a"]), exists(["a", "fork"])), ["fork"]);
});

test("a session opened before the panes come back is opened in them", () => {
  const left = w(2, ["a", "b"], 1);
  assert.equal(comeBack(left, SINGLE), left);
  assert.deepEqual(comeBack(left, openIn(SINGLE, "c", "active")), w(2, ["a", "c"], 1));
  assert.deepEqual(comeBack(left, openIn(SINGLE, "a", "active")), w(2, ["a", "b"], 0));
});
