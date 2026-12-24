import assert from "node:assert/strict";
import { beforeEach, test } from "node:test";
import { boxText, editOf, keepEdit, pruneEdits, storeEdit, typed, unsavedFiles } from "./docEdits.ts";
import { useDraftStorage as setStorage } from "./drafts.ts";

function disk(room = Infinity) {
  const m = new Map<string, string>();
  return {
    m,
    getItem: (k: string) => m.get(k) ?? null,
    setItem(k: string, v: string) {
      if (v.length > room) throw new Error("full");
      m.set(k, v);
    },
    removeItem: (k: string) => void m.delete(k),
    key: (i: number) => [...m.keys()][i] ?? null,
    get length() {
      return m.size;
    },
  };
}

const same = async (s: string) => s;
let d = disk();
beforeEach(() => {
  pruneEdits(() => false);
  d = disk();
  setStorage(d);
});

test("an edit is kept by session and file until it is saved", () => {
  keepEdit("s1", "docs/A.md", { base: "v1", text: "mine" });
  assert.deepEqual(editOf("s1", "docs/A.md"), { base: "v1", text: "mine" });
  assert.equal(editOf("s2", "docs/A.md"), null);
  assert.deepEqual(unsavedFiles("s1"), ["docs/A.md"]);
  keepEdit("s1", "docs/A.md", null);
  assert.equal(editOf("s1", "docs/A.md"), null);
  assert.deepEqual(unsavedFiles("s1"), []);
});

test("an edit comes back after a restart", async () => {
  d.setItem("freeloop.edit.s9/a.md", JSON.stringify({ base: "v1", text: "from before" }));
  assert.deepEqual(editOf("s9", "a.md"), { base: "v1", text: "from before" });
  assert.deepEqual(unsavedFiles("s9"), ["a.md"]);
  keepEdit("s9", "b.md", { base: "v2", text: "now" });
  await storeEdit("s9", "b.md", same);
  assert.deepEqual(JSON.parse(d.m.get("freeloop.edit.s9/b.md")!), { base: "v2", text: "now" });
  keepEdit("s9", "b.md", null);
  assert.equal(d.m.has("freeloop.edit.s9/b.md"), false);
});

test("what is in the storage and is no edit is none", () => {
  d.setItem("freeloop.edit.s1/a.md", "{");
  d.setItem("freeloop.edit.s1/b.md", "3");
  assert.equal(editOf("s1", "a.md"), null);
  assert.deepEqual(unsavedFiles("s1"), []);
});

test("a text with a secret, a long one and one there is no room for stay in memory, and no older one is left", async () => {
  const old = JSON.stringify({ base: "v1", text: "older" });
  const cases: [string, (s: string) => Promise<string>, number][] = [
    ["key sk-123", async (s) => s.replace("sk-123", "[redacted]"), Infinity],
    ["x".repeat(300 * 1024), same, Infinity],
    ["no room for this one, which is longer", same, old.length],
    ["the engine is gone", () => Promise.reject(new Error("gone")), Infinity],
  ];
  for (const [text, redact, room] of cases) {
    d = disk(room);
    setStorage(d);
    d.setItem("freeloop.edit.s1/a.md", old);
    keepEdit("s1", "a.md", { base: "v1", text });
    await storeEdit("s1", "a.md", redact);
    assert.equal(d.m.size, 0, text.slice(0, 20));
    assert.equal(editOf("s1", "a.md")?.text, text);
  }
});

test("an edit saved while it was being checked is not stored", async () => {
  keepEdit("s1", "a.md", { base: "v1", text: "mine" });
  const storing = storeEdit("s1", "a.md", same);
  keepEdit("s1", "a.md", null);
  await storing;
  assert.equal(d.m.size, 0);
});

test("a deleted session's edits go, and nothing else", async () => {
  for (const sid of ["kept", "gone"]) {
    keepEdit(sid, "a/b.md", { base: "v", text: sid });
    await storeEdit(sid, "a/b.md", same);
  }
  d.setItem("freeloop.draft.gone", "a message");
  pruneEdits((sid) => sid === "kept");
  assert.deepEqual([...d.m.keys()].sort(), ["freeloop.draft.gone", "freeloop.edit.kept/a/b.md"]);
  assert.equal(editOf("gone", "a/b.md"), null);
  assert.equal(editOf("kept", "a/b.md")?.text, "kept");
});

test("typing the file's own text again leaves nothing to save", () => {
  const file = { text: "one\r\ntwo\r\n", version: "v2" };
  assert.equal(boxText(file.text), "one\ntwo\n");
  assert.equal(typed(file, null, "one\ntwo\n"), null);
  const e = typed(file, null, "one\n2\n");
  assert.deepEqual(e, { base: "v2", text: "one\n2\n" });
  // The version first edited stays the edit's, so a file that changed since shows.
  assert.deepEqual(typed({ text: "other", version: "v3" }, e, "one\n3\n"), { base: "v2", text: "one\n3\n" });
});
