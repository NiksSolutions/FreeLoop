import { beforeEach, test } from "node:test";
import assert from "node:assert/strict";
import { boxChange, commandWord, draftOf, forgetDraft, forgetSent, pruneDrafts, rememberDraft, storeDraft, unsentOf, unsentText, useDraftStorage } from "./drafts.ts";
import { keep, keptOf, subscribeKept } from "./kept.ts";

function fakeStorage() {
  const m = new Map<string, string>();
  return {
    m,
    getItem: (k: string) => m.get(k) ?? null,
    setItem: (k: string, v: string) => void m.set(k, v),
    removeItem: (k: string) => void m.delete(k),
    key: (i: number) => [...m.keys()][i] ?? null,
    get length() {
      return m.size;
    },
  };
}
const same = async (s: string) => s;
type Named = { name: string };
const NONE: Named[] = [];
let disk = fakeStorage();
// Each test has sessions of its own, since what is in memory outlives a view on purpose.
let n = 0;
let sid = "";
beforeEach(() => {
  disk = fakeStorage();
  useDraftStorage(disk);
  sid = `ses_${++n}`;
});

test("a draft outlives its view and belongs to its session", () => {
  rememberDraft(sid, "half a thought");
  assert.equal(draftOf(sid), "half a thought");
  assert.equal(draftOf(`${sid}_other`), "");
});

test("a stored draft comes back after a restart", async () => {
  rememberDraft(sid, "half a thought");
  await storeDraft(sid, "half a thought", same);
  assert.equal(disk.getItem(`freeloop.draft.${sid}`), "half a thought");
});

test("what is stored is redacted, while what is typed stays as typed", async () => {
  rememberDraft(sid, "key sk-secret");
  await storeDraft(sid, "key sk-secret", async (s) => s.replace("sk-secret", "[REDACTED]"));
  assert.equal(disk.getItem(`freeloop.draft.${sid}`), "key [REDACTED]");
  assert.equal(draftOf(sid), "key sk-secret");
  assert.ok(![...disk.m.values()].join().includes("sk-secret"));
});

test("if redacting fails, nothing is written", async () => {
  rememberDraft(sid, "key sk-secret");
  await storeDraft(sid, "key sk-secret", async () => {
    throw new Error("no engine");
  });
  assert.equal(disk.m.size, 0);
});

test("a draft changed while redacting is not overwritten by the older text", async () => {
  rememberDraft(sid, "older");
  const storing = storeDraft(sid, "older", same);
  rememberDraft(sid, "");
  await storing;
  assert.equal(disk.m.size, 0);
});

test("sending or deleting the text removes it everywhere", async () => {
  rememberDraft(sid, "gone soon");
  await storeDraft(sid, "gone soon", same);
  keep(sid, "pictures", NONE, [{ name: "picture" }]);
  forgetDraft(sid);
  assert.equal(draftOf(sid), "");
  assert.deepEqual(keptOf(sid, "pictures", NONE), []);
  assert.equal(disk.m.size, 0);
  // Emptied by hand, the stored copy goes too, and no older one comes back.
  rememberDraft(sid, "again");
  await storeDraft(sid, "again", same);
  rememberDraft(sid, "");
  assert.equal(draftOf(sid), "");
  assert.equal(disk.m.size, 0);
});

test("a very long draft stays in memory only", async () => {
  const long = "x".repeat(70 * 1024);
  rememberDraft(sid, long);
  await storeDraft(sid, long, same);
  assert.equal(draftOf(sid), long);
  assert.equal(disk.m.size, 0);
});

test("drafts of deleted sessions are removed, and nothing else", () => {
  disk.setItem("freeloop.draft.kept", "a");
  disk.setItem("freeloop.draft.gone", "b");
  disk.setItem("freeloop.other", "c");
  pruneDrafts((id) => id === "kept");
  assert.deepEqual([...disk.m.keys()].sort(), ["freeloop.draft.kept", "freeloop.other"]);
});

test("without storage it still works in memory", async () => {
  useDraftStorage({
    getItem() {
      throw new Error("blocked");
    },
    setItem() {
      throw new Error("blocked");
    },
    removeItem() {
      throw new Error("blocked");
    },
    key: () => null,
    length: 0,
  });
  rememberDraft(sid, "kept");
  await storeDraft(sid, "kept", same);
  assert.equal(draftOf(sid), "kept");
  rememberDraft(sid, "");
  assert.equal(draftOf(sid), "");
});

test("once a message is taken, only what was sent leaves the box", () => {
  assert.equal(unsentText("fix the test", "fix the test"), "");
  assert.equal(unsentText("  fix the test \n", "  fix the test \n"), "");
  // Typed after it while the engine was starting the agent.
  assert.equal(unsentText("fix the test\nand the docs", "fix the test"), "and the docs");
  assert.equal(unsentText("fix the test and", "fix the test "), "and");
  // Written anew, or changed inside what was sent: nothing typed is thrown away.
  assert.equal(unsentText("something else", "fix the test"), "something else");
  assert.equal(unsentText("fix a test", "fix the test"), "fix a test");
  // A message of pictures only leaves what was typed meanwhile.
  assert.equal(unsentText("about these", ""), "about these");
  const a = { name: "a" };
  const b = { name: "b" };
  assert.deepEqual(unsentOf([a, b], [a]), [b]);
  assert.deepEqual(unsentOf([b], [a]), [b]);
});

test("what was typed and attached while a message was being taken stays, stored too", async () => {
  const a = { name: "a" };
  const b = { name: "b" };
  rememberDraft(sid, "first part");
  keep(sid, "attached", NONE, [a]);
  // The view sends, then the user goes on typing and attaching while the engine waits.
  rememberDraft(sid, (now) => now + "\nsecond part");
  keep(sid, "attached", NONE, (list) => [...list, b]);
  forgetSent(sid, { text: "first part", extras: { attached: [a], pictures: [] } }, same);
  assert.equal(draftOf(sid), "second part");
  assert.deepEqual(keptOf(sid, "attached", NONE), [b]);
  await new Promise((r) => setTimeout(r, 0));
  assert.equal(disk.getItem(`freeloop.draft.${sid}`), "second part");
  // Nothing new: the box and the stored copy are empty.
  forgetSent(sid, { text: "second part", extras: { attached: [b] } }, same);
  assert.equal(draftOf(sid), "");
  assert.deepEqual(keptOf(sid, "attached", NONE), []);
  assert.equal(disk.m.size, 0);
});

test("a view opened while a message is on its way sees the text go once it is taken", async () => {
  // Sent, and the session is left and opened again before the engine has the message
  // (issue 157): the new view starts with the text, and must not go on showing it.
  rememberDraft(sid, "fix the test");
  await storeDraft(sid, "fix the test", same);
  const seen: string[] = [];
  const leave = subscribeKept(() => seen.push(draftOf(sid)));
  forgetSent(sid, { text: "fix the test" }, same);
  leave();
  assert.deepEqual(seen, [""]);
  assert.equal(disk.m.size, 0);
});

test("a draft from before a restart is there until it is changed, and gone once it is emptied", async () => {
  disk.setItem(`freeloop.draft.${sid}`, "half a thought");
  assert.equal(draftOf(sid), "half a thought");
  rememberDraft(sid, (now) => now + ", finished");
  assert.equal(draftOf(sid), "half a thought, finished");
  const other = `${sid}_other`;
  disk.setItem(`freeloop.draft.${other}`, "sent as it was");
  forgetSent(other, { text: "sent as it was" }, same);
  assert.equal(draftOf(other), "");
  assert.equal(disk.getItem(`freeloop.draft.${other}`), null);
});

test("a command chosen as its name is typed takes the name's place, and what follows stays", () => {
  // A command with text for the box, a stage's say.
  assert.deepEqual(boxChange("/pl", "/plan ", true), { put: "/plan " });
  assert.deepEqual(boxChange("/pl the login page", "/plan ", true), { put: "/plan the login page" });
  // A mode: the name goes.
  assert.deepEqual(boxChange("/plan", "", true), { put: "" });
  assert.deepEqual(boxChange("/pla fix it", "", true), { put: "fix it" });
  // An MCP prompt runs at once; once the engine has it, the name typed leaves the box.
  assert.equal(commandWord("/review"), "/review");
  assert.equal(commandWord("/rev the rest"), "/rev");
  assert.equal(unsentText("/rev the rest", commandWord("/rev the rest")), "the rest");
  assert.equal(unsentText(" /review\n", commandWord(" /review\n")), "");
  assert.equal(commandWord("not a command"), "");
});

test("a command, a stage or a rewind from elsewhere leaves a typed draft, or asks first (issue 118)", () => {
  const draft = "half a thought";
  // /plan from the palette, or an MCP prompt: nothing for the box, so the draft stays.
  assert.equal(boxChange(draft, "", false), null);
  // "Start workflow…" and the stage strip's Next: the stage's name goes into an empty box,
  // and in place of a draft once the user agrees.
  assert.deepEqual(boxChange("", "/plan ", false), { put: "/plan " });
  assert.deepEqual(boxChange(" \n", "/plan ", false), { put: "/plan " });
  assert.deepEqual(boxChange(draft, "/plan ", false), { put: "/plan ", ask: true });
  // A rewind's message alike.
  assert.deepEqual(boxChange("", "fix the test", false), { put: "fix the test" });
  assert.deepEqual(boxChange(draft, "fix the test", false), { put: "fix the test", ask: true });
  // Already in the box: nothing to replace.
  assert.equal(boxChange("fix the test\n", "fix the test", false), null);
  assert.equal(boxChange("/plan ", "/plan ", false), null);
});

test("a command that sends no attachments leaves them", () => {
  const a = { name: "a" };
  rememberDraft(sid, "/review");
  keep(sid, "attached", NONE, [a]);
  forgetSent(sid, { text: "/review" }, same);
  assert.equal(draftOf(sid), "");
  assert.deepEqual(keptOf(sid, "attached", NONE), [a]);
});
