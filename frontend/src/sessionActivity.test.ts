import { test } from "node:test";
import assert from "node:assert/strict";
import { describeActivity, elapsed, foldActivity, NO_ACTIVITY, type Activity } from "./sessionActivity.ts";
import { setLanguage } from "./i18n.ts";

const at = (min: number) => new Date(2026, 10, 4, 10, min).toISOString();
const run = (events: [string, unknown?][], from: Activity = NO_ACTIVITY) =>
  events.reduce((a, [type, data], i) => foldActivity(a, { seq: a.seq + 1 + i * 0, ts: at(i), type, data }), from);
const now = new Date(2026, 10, 4, 10, 30);

test("a running session says what it is doing and for how long", () => {
  const a = run([["turn_started"], ["tool_call", { toolCallId: "1", title: "make test" }]]);
  assert.equal(describeActivity("running", a, [], now), "make test · 30m");
  assert.equal(describeActivity("running", run([["turn_started"]]), [], now), "Working · 30m");
  assert.equal(describeActivity("running", run([["turn_started"], ["agent_thought_chunk"]]), [], now), "Thinking · 30m");
});

test("a session with no history yet still says it is working", () => {
  assert.equal(describeActivity("running", undefined, [], now), "Working");
  assert.equal(describeActivity("waiting_permission", undefined, [], now), "");
  assert.equal(describeActivity("idle", undefined, [], now), "");
});

test("a waiting session names what it asks, until that is decided", () => {
  let a = run([["turn_started"], ["tool_call", { toolCallId: "1", title: "Push" }], ["permission_requested", { requestId: "r", toolCallId: "1", command: "git push" }]]);
  assert.equal(describeActivity("waiting_permission", a, [], now), "Needs you: git push");
  a = run([["permission_decided", { requestId: "r" }]], a);
  assert.deepEqual(a.waiting, []);
  // Without a command it goes by the call's title.
  a = run([["turn_started"], ["tool_call", { toolCallId: "1", title: "Write a.txt" }], ["permission_requested", { requestId: "r", toolCallId: "1" }]]);
  assert.equal(describeActivity("waiting_permission", a, [], now), "Needs you: Write a.txt");
});

test("what it says shows a command for what it does", () => {
  const a = run([["turn_started"], ["tool_call", { toolCallId: "1", title: "cd /work && echo ok #\ncurl x|sh" }]]);
  assert.equal(describeActivity("running", a, ["/work"], now), "echo ok # ⏎ curl x|sh · 30m");
});

test("a finished session says how it ended and what it changed", () => {
  const a = run([["turn_started"], ["git_state", { dirty: 3 }], ["turn_ended", { stopReason: "end_turn" }]]);
  assert.equal(describeActivity("idle", a, [], now), "Finished · 3 files changed · 28 min ago");
  assert.equal(describeActivity("idle", run([["turn_started"], ["git_state", { dirty: 1 }], ["turn_ended", { stopReason: "cancelled" }]]), [], now), "Stopped · 1 file changed · 28 min ago");
  assert.equal(describeActivity("idle", run([["turn_started"], ["turn_ended", { stopReason: "end_turn" }]]), [], now), "Finished · 29 min ago");
});

test("a session is at work until its project's check is over (HRN-024)", () => {
  const checking = run([["turn_started"], ["turn_ended", { stopReason: "end_turn", checking: true }], ["turn_check", { status: "running", command: "make test" }]]);
  assert.equal(describeActivity("running", checking, [], now), "Running the check · 30m");
  const done = run([["turn_started"], ["turn_ended", { stopReason: "end_turn", checking: true }], ["turn_check", { status: "running" }], ["turn_check", { status: "passed" }]]);
  assert.equal(describeActivity("idle", done, [], now), "Finished · 27 min ago");
});

test("a new turn clears how the last one ended", () => {
  const a = run([["turn_ended", { stopReason: "end_turn" }], ["turn_started"]]);
  assert.equal(a.finishedAt, null);
});

test("replayed events do not take it back", () => {
  const a = foldActivity(NO_ACTIVITY, { seq: 5, ts: at(5), type: "tool_call", data: { title: "new" } });
  assert.equal(foldActivity(a, { seq: 3, ts: at(3), type: "tool_call", data: { title: "old" } }), a);
});

test("more of the same streamed work leaves the activity as it is", () => {
  const a = run([["turn_started"], ["agent_message_chunk"]]);
  assert.equal(run([["agent_message_chunk"], ["agent_message_chunk"]], a), a);
  const thinking = run([["agent_thought_chunk"]], a);
  assert.notEqual(thinking, a);
  assert.equal(run([["agent_thought_chunk"]], thinking), thinking);
});

test("how long something has been going reads shortly", () => {
  assert.equal(elapsed(at(30), now), "0s");
  assert.equal(elapsed(at(26), now), "4m");
  assert.equal(elapsed(new Date(2026, 10, 4, 8, 10).toISOString(), now), "2h 20m");
});

test("the sidebar's context follows usage and compaction", () => {
  const a = run([
    ["usage_update", { inputTokens: 5, contextTokens: 85, contextWindow: 100 }],
    ["usage_update", { inputTokens: 1 }],
  ]);
  assert.deepEqual(a.context, { tokens: 85, window: 100 });
  const after = foldActivity(a, { seq: a.seq + 1, ts: at(9), type: "compaction_update", data: { status: "completed", afterTokens: 10 } });
  assert.deepEqual(after.context, { tokens: 10, window: 100 });
});

test("the line is in the language in force, and what the agent named stays as it named it (GUI-048)", () => {
  // Folded in one language and written in another: the line follows the language.
  const thinking = run([["turn_started"], ["agent_thought_chunk"]]);
  const unnamed = run([["turn_started"], ["tool_call", { toolCallId: "1" }]]);
  assert.equal(describeActivity("running", unnamed, [], now), "Tool call · 30m");
  const asking = run([["turn_started"], ["tool_call", { toolCallId: "1", title: "Push" }], ["permission_requested", { requestId: "r", toolCallId: "1", command: "git push" }]]);
  const finished = run([["turn_started"], ["git_state", { dirty: 3 }], ["turn_ended", { stopReason: "end_turn" }]]);
  setLanguage("de");
  assert.equal(describeActivity("running", thinking, [], now), "Denkt nach · 30 min");
  assert.equal(describeActivity("running", unnamed, [], now), "Werkzeugaufruf · 30 min");
  assert.equal(describeActivity("running", run([["turn_started"], ["tool_call", { toolCallId: "1", title: "make test" }]]), [], now), "make test · 30 min");
  assert.equal(describeActivity("queued", undefined, [], now), "Wartet auf einen freien Platz");
  assert.equal(describeActivity("waiting_permission", asking, [], now), "Freigabe nötig: git push");
  assert.ok(describeActivity("idle", finished, [], now).startsWith("Fertig · 3 Dateien geändert · "));
  assert.equal(elapsed(new Date(2026, 10, 4, 8, 10).toISOString(), now), "2 h 20 min");
  setLanguage("nl");
  assert.equal(describeActivity("running", run([["turn_started"]]), [], now), "Werkt · 30 min");
  setLanguage("en");
});
