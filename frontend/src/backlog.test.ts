import assert from "node:assert/strict";
import { test } from "node:test";
import { counts, trouble, typeLabel, type BacklogItem } from "./backlog.ts";
import { setLanguage } from "./i18n.ts";

const item = (over: Partial<BacklogItem>): BacklogItem => ({ id: "001", title: "One", state: "ready", type: "afk", waitsOn: [], ...over });

test("an issue says what is wrong with it", () => {
  assert.equal(trouble(item({ waitsOn: ["001-store"] })), "");
  assert.equal(trouble(item({ cycle: true, waitsOn: ["002"] })), "waits on itself through others");
  assert.match(trouble(item({ problem: "no frontmatter" })), /can't be read/);
  assert.equal(typeLabel(item({ type: "human" })), "Human");
});

// GUI-048: the app's words follow the language; the issues' ids and a file's problem
// stay as written.
test("an issue's type and trouble are in the language in force", () => {
  setLanguage("de");
  assert.equal(trouble(item({ problem: "no frontmatter" })), "nicht lesbar: no frontmatter");
  assert.equal(typeLabel(item({ type: "human" })), "Mensch");
  setLanguage("nl");
  assert.equal(trouble(item({ cycle: true })), "wacht via andere op zichzelf");
  setLanguage("en");
});

test("a backlog counts what can run", () => {
  const c = counts([item({}), item({ state: "blocked" }), item({ type: "human" }), item({ state: "done" }), item({ problem: "x" })]);
  assert.deepEqual(c, { open: 4, afkReady: 1 });
  assert.deepEqual(counts(null), { open: 0, afkReady: 0 });
});
