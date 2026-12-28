import { beforeEach, test } from "node:test";
import assert from "node:assert/strict";
import { forgetKept, keep, keptOf, subscribeKept } from "./kept.ts";

// Each test has sessions of its own, since what is kept outlives a view on purpose.
let n = 0;
let sid = "";
beforeEach(() => {
  sid = `ses_kept_${++n}`;
});

const NONE: never[] = [];

test("what is kept belongs to its session and its name", () => {
  assert.equal(keptOf(sid, "commit", ""), "");
  keep(sid, "commit", "", "Fix the login");
  assert.equal(keptOf(sid, "commit", ""), "Fix the login");
  assert.equal(keptOf(sid, "note", ""), "");
  assert.equal(keptOf(`${sid}0`, "commit", ""), "");
  // Emptied by hand it stays empty, whatever a view would start with.
  keep(sid, "commit", "Suggested", "");
  assert.equal(keptOf(sid, "commit", "Suggested"), "");
});

test("a change that comes once the view is gone is there for the next one", () => {
  // The view starts reading two files and is left before either is read.
  let drawn = 0;
  const leave = subscribeKept(() => drawn++);
  keep(sid, "files", NONE as string[], (list) => [...list, "a.txt"]);
  leave();
  keep(sid, "files", NONE as string[], (list) => [...list, "b.txt"]);
  assert.deepEqual(keptOf(sid, "files", NONE as string[]), ["a.txt", "b.txt"]);
  assert.equal(drawn, 1);
  assert.deepEqual(NONE, []);
});

test("the views hear of a change, and of nothing when it changes nothing", () => {
  let heard = 0;
  const leave = subscribeKept(() => heard++);
  keep(sid, "sending", 0, 1);
  keep(sid, "sending", 0, 1);
  keep(sid, "other", 0, (now) => now);
  keep(sid, "files", NONE, NONE);
  assert.equal(heard, 1);
  leave();
});

test("a session that is forgotten leaves nothing behind, and the others stay", () => {
  keep(sid, "commit", "", "gone");
  keep(sid, "sending", 0, 1);
  keep(`${sid}0`, "commit", "", "stays");
  let heard = 0;
  const leave = subscribeKept(() => heard++);
  forgetKept(sid);
  assert.equal(heard, 1);
  leave();
  assert.equal(keptOf(sid, "commit", ""), "");
  assert.equal(keptOf(sid, "sending", 0), 0);
  assert.equal(keptOf(`${sid}0`, "commit", ""), "stays");
});
