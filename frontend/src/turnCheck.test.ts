import test from "node:test";
import assert from "node:assert/strict";
import { checkFollows, checkOver, checkRound, checkTitle, fromApp, sentByApp, VIA_AGENT } from "./turnCheck.ts";

const facts = (over: object) => ({ status: "failed", round: 0, rounds: 3, sent: "", held: "", ...over });

test("a check is over unless it runs or its failure sent the agent back to work (HRN-024)", () => {
  assert.equal(checkOver({ status: "running" }), false);
  assert.equal(checkOver({ status: "failed", sent: "round" }), false);
  assert.equal(checkOver({ status: "failed", sent: "message" }), true);
  assert.equal(checkOver({ status: "failed" }), true);
  assert.equal(checkOver({ status: "passed" }), true);
});

test("a failed check says what happens with it (HRN-024)", () => {
  const says = (over: object) => [checkTitle(facts(over)), checkRound(facts(over)), checkFollows(facts(over))];
  assert.deepEqual(says({ sent: "round" }), ["Check failed", "", "Sent back to the agent, round 1 of 3."]);
  assert.deepEqual(says({ sent: "round", round: 1 }), ["Check failed", "after round 1 of 3", "Sent back to the agent, round 2 of 3."]);
  assert.deepEqual(says({ sent: "message" }), ["Check failed", "", "Sent to the agent with the message that was waiting."]);
  assert.deepEqual(says({ held: "The daily budget of $10.00 is reached ($11.00 spent)" }), ["Check failed", "", "Not sent back to the agent: The daily budget of $10.00 is reached ($11.00 spent)"]);
  assert.deepEqual(says({ round: 3 }), ["The check still fails", "after round 3 of 3", "That was the last round, so it is not sent back again."]);
  // A project that only shows the result, and a check from before there were rounds.
  assert.deepEqual(says({ rounds: 0 }), ["Check failed", "", ""]);
  assert.deepEqual(says({ status: "passed", round: 1 }), ["Check passed", "after round 1 of 3", ""]);
});

test("the app's own messages are told from the user's", () => {
  assert.deepEqual([undefined, "", "phone:Anna", "constructor", "helpers", "check", "limit"].map(fromApp), [false, false, false, false, true, true, true]);
  assert.equal(sentByApp("limit"), "Sent by Freeloop: the limit has reset, so the session goes on");
  assert.equal(sentByApp("phone:Anna"), "");
  // HRN-025: nor is what an agent tells its subagent the user's.
  assert.equal(sentByApp(VIA_AGENT), "From the agent that started this subagent");
});
