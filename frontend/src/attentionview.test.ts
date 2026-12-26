import { test } from "node:test";
import assert from "node:assert/strict";
import { commandSaysAll, currentOf, editPreview, keyAnswers, moved, oldestFirst, proposedEdit } from "./attentionview.ts";

const r = (id: string, at: string) => ({ requestId: id, createdAt: at });

test("requests across sessions, the longest wait first", () => {
  const list = oldestFirst([[r("b", "2026-11-03T10:00:00Z")], null, [r("a", "2026-11-03T09:00:00Z"), r("c", "2026-11-03T11:00:00Z")]]);
  assert.deepEqual(list.map((x) => x.requestId), ["a", "b", "c"]);
});

test("the keys act on the chosen request while it waits, then on the longest wait", () => {
  const list = [r("a", ""), r("b", "")];
  assert.equal(currentOf(list, "b"), "b");
  assert.equal(currentOf(list, "gone"), "a");
  assert.equal(currentOf(list, null), "a");
  assert.equal(currentOf([], "a"), null);
});

test("moving stops at the ends", () => {
  const list = [r("a", ""), r("b", "")];
  assert.equal(moved(list, "a", 1), "b");
  assert.equal(moved(list, "b", 1), "b");
  assert.equal(moved(list, "a", -1), "a");
  assert.equal(moved([], "a", 1), null);
});

test("an edit's change is found in the spellings in use", () => {
  assert.deepEqual(editPreview({ path: "a", old_string: "x", new_string: "y" }), { oldText: "x", newText: "y" });
  assert.deepEqual(editPreview({ oldText: "x", newText: "y" }), { oldText: "x", newText: "y" });
  assert.deepEqual(editPreview({ path: "a", content: "new" }), { oldText: "", newText: "new" });
  // goose's edit; a tool that inserts after a line has no text it replaces.
  assert.deepEqual(editPreview({ path: "a", before: "x", after: "y" }), { oldText: "x", newText: "y" });
  assert.deepEqual(editPreview({ path: "a", after: "x", content: "y" }), { oldText: "", newText: "y" });
  assert.equal(editPreview({ command: "ls" }), null);
  assert.equal(editPreview(null), null);
  assert.equal(editPreview("text"), null);
});

test("only an edit call's input reads as a change to a file", () => {
  assert.deepEqual(proposedEdit("edit", { path: "notes.md", content: "hi\n" }), { oldText: "", newText: "hi\n" });
  assert.deepEqual(proposedEdit("edit", { file_path: "a.go", old_string: "x", new_string: "y" }), { oldText: "x", newText: "y" });
  // An MCP tool's content, a message's text, is not a file's.
  assert.equal(proposedEdit("other", { channel: "dev", content: "hello" }), null);
  assert.equal(proposedEdit(undefined, { path: "a", content: "x" }), null);
  assert.equal(proposedEdit("edit", { path: "a" }), null);
});

test("a command is all there is to a request, unless the request says there may be more", () => {
  assert.equal(commandSaysAll({ command: "ls" }), true);
  // goose passes on another agent's call: { command: "create", path: "a.sh", file_text: "…" }.
  assert.equal(commandSaysAll({ command: "create", detail: "it may do more than is shown here" }), false);
  assert.equal(commandSaysAll({ detail: "a helper on Codex" }), false);
  assert.equal(commandSaysAll({}), false);
});

test("an approval key answers the current request only on screen, and not from another request's card", () => {
  const card = {};
  const other = {};
  const inside = (home: unknown) => ({ closest: (s: string) => (s === ".attention-request" ? home : null) });
  assert.equal(keyAnswers(inside(null), card, true), true);
  assert.equal(keyAnswers(null, card, true), true);
  assert.equal(keyAnswers(inside(card), card, true), true);
  // ⌘↩ in another request's note meant that request.
  assert.equal(keyAnswers(inside(other), card, true), false);
  // A card out of view takes no key.
  assert.equal(keyAnswers(inside(card), card, false), false);
  assert.equal(keyAnswers(null, card, false), false);
});
