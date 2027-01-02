import { test } from "node:test";
import assert from "node:assert/strict";
import { commandSaysAll, currentOf, editPreview, keyAnswers, moved, oldestFirst, proposedEdit, rowAnswers } from "./attentionview.ts";
import type { PermissionState, ToolItem } from "./transcript.ts";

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
  assert.equal(commandSaysAll({ command: "ls", input: { command: "ls", description: "List the files", run_in_background: false, env: {}, cwd: "", timeout: null } }), true);
  assert.equal(commandSaysAll({ command: "git status", input: { command: ["git", "status"] } }), true);
  // What else an agent gives a command: nothing else on a row or the phone said it.
  for (const more of [{ dangerouslyDisableSandbox: true }, { cwd: "/etc" }, { timeout_seconds: 600 }, { env: { PATH: "/tmp" } }])
    assert.equal(commandSaysAll({ command: "ls", input: { command: "ls", ...more } }), false, JSON.stringify(more));
  // An input that is no object says the command again, or something else.
  assert.equal(commandSaysAll({ command: "ls", input: "ls" }), true);
  assert.equal(commandSaysAll({ command: "ls", input: "ls; rm -rf build" }), false);
  assert.equal(commandSaysAll({ command: "ls", input: ["rm", "-rf", "build"] }), false);
  // goose passes on another agent's call: { command: "create", path: "a.sh", file_text: "…" }.
  assert.equal(commandSaysAll({ command: "create", detail: "it may do more than is shown here" }), false);
  assert.equal(commandSaysAll({ detail: "a helper on Codex" }), false);
  assert.equal(commandSaysAll({}), false);
});

// A call that waits for the user, by default one that runs a command.
const options = [
  { optionId: "1", name: "Yes, and do not ask again", kind: "allow_always" },
  { optionId: "2", name: "Yes", kind: "allow_once" },
  { optionId: "3", name: "No", kind: "reject_once" },
];
const waiting = (request: Partial<PermissionState>, call: Partial<ToolItem> = {}) =>
  ({
    kind: "tool",
    key: "k",
    toolCallId: "t",
    tool: "shell",
    title: "npm test",
    toolKind: "execute",
    status: "pending",
    input: { command: "npm test" },
    content: [],
    permission: { requestId: "r", options, ...request },
    ...call,
  }) as ToolItem;
// What a row offers for it, by the options' kinds.
const offers = (item: ToolItem, room?: number) => Object.values(rowAnswers(item, room)).flatMap((o) => (o ? [o.kind] : []));

test("a row allows a command it says in full, and leaves every other request to its card", () => {
  const command = { kind: "execute", command: "npm test" };
  assert.deepEqual(offers(waiting(command)), ["allow_once", "reject_once"]);
  assert.deepEqual(offers(waiting({ ...command, paths: ["/p/web"] })), ["allow_once", "reject_once"]);
  for (const [what, item] of Object.entries({
    "an edit": waiting({ kind: "edit", paths: ["/p/a"] }, { toolKind: "edit", tool: "write_file", title: "Write a", input: { path: "a", content: "x" } }),
    "an MCP tool's call": waiting({ kind: "other" }, { toolKind: "other", tool: "mcp__mail__send", title: "mail: send", input: { to: "a@example.com" } }),
    "a helper's start": waiting({ kind: "other", detail: "Codex, in ask mode: tidy up" }, { toolKind: "other" }),
    "a command that may not be all": waiting({ ...command, detail: "it may do more than is shown here" }),
    "a command with more to it": waiting(command, { input: { command: "npm test", dangerouslyDisableSandbox: true } }),
    "a guard hook that failed": waiting({ ...command, hookFailed: "guard.sh: exit 3" }),
    "a command that leaves the sandbox": waiting({ ...command, leavesSandbox: true }),
    "a form": waiting({ ...command, form: { server: "db", message: "Which region?" } }),
  }))
    assert.deepEqual(offers(item), ["reject_once"], what);
});

test("a row answers no plan, and nothing that is not once", () => {
  const plan = { plan: "1. Tidy up" };
  for (const item of [
    waiting({ kind: "switch_mode" }, { toolKind: "switch_mode", input: plan }),
    waiting({ kind: "switch_mode" }, { toolKind: "switch_mode", tool: "present_plan", input: plan }),
    // By the request's kind alone, or by the call's, as its card is drawn.
    waiting({ kind: "switch_mode", command: "ls" }, { toolKind: "other", input: { mode: "code" } }),
    waiting({ kind: "other", command: "ls" }, { toolKind: "switch_mode", input: plan }),
  ])
    assert.deepEqual(offers(item), []);
  assert.deepEqual(offers(waiting({ command: "ls", options: [options[0], { optionId: "4", name: "Never", kind: "reject_always" }] })), []);
  assert.deepEqual(offers(waiting({}, { permission: undefined })), []);
});

test("a row with room for a short command alone allows no other", () => {
  assert.deepEqual(offers(waiting({ command: "npm test" }), 8), ["allow_once", "reject_once"]);
  assert.deepEqual(offers(waiting({ command: "npm test" }), 7), ["reject_once"]);
  // A line break and a hidden character are drawn as more than one.
  assert.deepEqual(offers(waiting({ command: "ls\nrm x" }), 7), ["reject_once"]);
  assert.deepEqual(offers(waiting({ command: "ls\u200b" }), 7), ["reject_once"]);
  assert.deepEqual(offers(waiting({ command: "npm test", paths: ["/etc"] }), 80), ["reject_once"]);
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
