import assert from "node:assert/strict";
import { test } from "node:test";
import type { SessionHold } from "./api.ts";
import { holdLines, holdLook } from "./hold.ts";

const hold = (over: Partial<SessionHold>): SessionHold => ({ by: "sandbox", environment: "Local, sandboxed", network: "localhost", hosts: [], write: [], host: "", changed: false, ...over });

test("a session is marked for what holds it, and one with nothing around it is not (GUI-058)", () => {
  assert.equal(holdLook("sandbox")?.tone, "ok");
  assert.equal(holdLook("container")?.tone, "ok");
  assert.equal(holdLook("remote")?.tone, "plain");
  // An agent the sandbox does not hold looks different by its shape too, not by colour alone.
  assert.equal(holdLook("outside")?.tone, "warn");
  assert.notEqual(holdLook("outside")?.icon, holdLook("sandbox")?.icon);
  for (const by of [undefined, "", "something new", "constructor"]) assert.equal(holdLook(by), null);
});

test("the mark opens to what the sandbox lets through", () => {
  const text = (over: Partial<SessionHold>) => holdLines(hold(over), "Claude Code").join("\n");
  assert.match(text({}), /This computer only|this computer only/);
  assert.match(text({ network: "none" }), /no network/);
  assert.match(text({ network: "hosts", hosts: ["registry.npmjs.org", "*.github.com"] }), /registry\.npmjs\.org, \*\.github\.com/);
  assert.match(text({ write: ["~/cache"] }), /~\/cache/);
  assert.match(text({}), /always asks/);
});

test("an agent out of the sandbox is never said to be in it", () => {
  const lines = holdLines(hold({ by: "outside" }), "Claude Code");
  assert.match(lines[0], /^Claude Code runs its own commands, outside/);
  assert.ok(!lines.some((l) => /write only/.test(l)));
  assert.match(lines.join(" "), /Docker/);
});

test("a changed environment is said to apply later", () => {
  assert.ok(!holdLines(hold({}), "a").some((l) => /changed/.test(l)));
  assert.match(holdLines(hold({ changed: true }), "a").at(-1)!, /starts again/);
  assert.match(holdLines(hold({ by: "remote", host: "devbox" }), "a")[0], /devbox/);
  // The sandbox was taken away while the badge still stood.
  assert.equal(holdLines(hold({ by: "" }), "a").length, 1);
});
