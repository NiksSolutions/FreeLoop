import { test } from "node:test";
import assert from "node:assert/strict";
import { optimizerCounts, apply, awaitingDecision, buildView as foldOnce, emptyTranscript, transcriptFrom, viewOf, withEarlier, type SessionView, type Transcript, HELD_BY, hookFailedText, lineDiff, noRuleNote, ownInOrder, panelData, shownDiff, splitMissed, toolRuns, turnRuns, type Item, type TranscriptEvent } from "./transcript.ts";
import { setLanguage } from "./i18n.ts";

// stepped folds events the way a window gets them: in batches through apply, the view
// taken after each (NFR-PERF-001). cuts says where the batches end.
function stepped(events: readonly TranscriptEvent[], cuts: readonly number[]): SessionView {
  // Built as apply does, but without its demand that seqs run from 1: some fixtures start later.
  const held: TranscriptEvent[] = [];
  let view = viewOf({ events: held, length: 0, lastSeq: 0, firstSeq: 1 });
  let from = 0;
  for (const to of [...cuts, events.length]) {
    if (to <= from) continue;
    held.push(...events.slice(from, to));
    view = viewOf({ events: held, length: held.length, lastSeq: events[to - 1].seq, firstSeq: 1 });
    from = to;
  }
  return view;
}

// buildView here is the fold at once, and every use of it in this file also checks that
// the same events folded in steps (one at a time, in halves, and at seeded random cuts)
// give an equal view: the fold goes on from where it was without drifting.
function buildView(events: readonly TranscriptEvent[]): SessionView {
  const once = foldOnce(events);
  const n = events.length;
  const rand = (seed: number) => () => ((seed = (seed * 1103515245 + 12345) & 0x7fffffff) / 0x7fffffff);
  const ones = Array.from({ length: n }, (_, i) => i);
  const random = (seed: number) => {
    const r = rand(seed);
    return Array.from({ length: Math.ceil(n / 3) }, () => Math.floor(r() * n)).sort((a, b) => a - b);
  };
  for (const cuts of [ones, [n >> 1], random(1), random(2), random(3)]) assert.deepStrictEqual(stepped(events, cuts), once);
  return once;
}

const ev = (seq: number, data: unknown = {}): TranscriptEvent => ({
  v: 1,
  seq,
  ts: "2026-10-28T00:00:00Z",
  sid: "ses_1",
  type: "notice",
  data,
});

test("appends contiguous events", () => {
  const r = apply(emptyTranscript, [ev(1), ev(2)]);
  assert.equal(r.missingAfter, null);
  assert.equal(r.transcript.lastSeq, 2);
  assert.deepEqual(r.transcript.events.map((e) => e.seq), [1, 2]);
});

test("accepts out-of-order input within one batch", () => {
  const r = apply(emptyTranscript, [ev(2), ev(1), ev(3)]);
  assert.equal(r.transcript.lastSeq, 3);
  assert.equal(r.missingAfter, null);
});

test("ignores duplicates and returns the same object when nothing changes", () => {
  const t = apply(emptyTranscript, [ev(1), ev(2)]).transcript;
  const r = apply(t, [ev(1), ev(2)]);
  assert.equal(r.transcript, t);
  assert.equal(r.missingAfter, null);
});

test("stops at a gap and reports where to fetch from", () => {
  const t = apply(emptyTranscript, [ev(1)]).transcript;
  const r = apply(t, [ev(2), ev(4), ev(5)]);
  assert.equal(r.transcript.lastSeq, 2);
  assert.equal(r.missingAfter, 2);
});

test("replay then live is the same as live alone", () => {
  const replayed = apply(apply(emptyTranscript, [ev(1), ev(2)]).transcript, [ev(2), ev(3)]).transcript;
  const live = apply(emptyTranscript, [ev(1), ev(2), ev(3)]).transcript;
  assert.deepEqual(replayed, live);
});

const at = (seq: number, type: string, data: unknown): TranscriptEvent => ({ v: 1, seq, ts: "2026-10-28T00:00:00Z", sid: "s", type, data });

test("a request a failed guard hook put to the user says so", () => {
  const v = buildView([
    at(1, "tool_call", { toolCallId: "c1", title: "Write a.go", kind: "edit", status: "pending" }),
    at(2, "permission_requested", { requestId: "r1", toolCallId: "c1", hookFailed: 'the pre_tool_use hook "guard" timed out after 1 s', options: [] }),
    at(3, "tool_call", { toolCallId: "c2", title: "Write b.go", kind: "edit", status: "pending" }),
    at(4, "permission_requested", { requestId: "r2", toolCallId: "c2", options: [] }),
  ]);
  const [a, b] = v.items as any[];
  assert.equal(a.permission.hookFailed, 'the pre_tool_use hook "guard" timed out after 1 s');
  assert.equal(b.permission.hookFailed, undefined);
  assert.match(hookFailedText(a.permission.hookFailed), /guard hook did not answer: the pre_tool_use hook "guard" timed out after 1 s\./);
});

// HRN-023: the agent's start_helper call is allowed as a think call, then the app asks
// whether the helper may start, on the same card, which waits again, in the panel too,
// and says which agent and model the helper would get.
test("a helper's start asks on the call's card and says what the helper would be", () => {
  const v = buildView([
    at(1, "tool_call", { toolCallId: "s1", title: "Start a helper: Review", kind: "think", status: "pending", tool: "start_helper" }),
    at(2, "permission_decided", { requestId: "r0", toolCallId: "s1", outcome: "allowed", actor: "policy" }),
    at(3, "tool_call_update", { toolCallId: "s1", status: "in_progress" }),
    at(4, "permission_requested", { requestId: "r1", toolCallId: "s1", tool: "helper:codex", detail: "A helper on Codex, gpt-5, in ask mode, told: Review the diff.", options: [{ optionId: "allow_once", name: "Allow once", kind: "allow_once" }] }),
  ]);
  assert.equal(v.items.length, 1);
  const card = v.items[0] as any;
  assert.equal(card.permission.requestId, "r1");
  assert.equal(card.permission.decided, undefined);
  assert.equal(card.permission.detail, "A helper on Codex, gpt-5, in ask mode, told: Review the diff.");
  assert.deepEqual(panelData(v).pending.map((i) => i.toolCallId), ["s1"]);
});

test("a request says beforehand when Allow always would save no rule", () => {
  const v = buildView([
    at(1, "tool_call", { toolCallId: "c1", title: "mysql", kind: "execute", status: "pending" }),
    at(2, "permission_requested", { requestId: "r1", toolCallId: "c1", command: "mysql --password=hunter2 app", noRule: "credential", options: [] }),
    at(3, "tool_call", { toolCallId: "c2", title: "make", kind: "execute", status: "pending" }),
    at(4, "permission_requested", { requestId: "r2", toolCallId: "c2", command: "make test", options: [] }),
  ]);
  const [a, b] = v.items as any[];
  assert.equal(a.permission.noRule, "credential");
  assert.equal(b.permission.noRule, undefined);
  // A password keeps a rule out of rules.yaml, not out of the session.
  assert.match(noRuleNote(a.permission.noRule, "global"), /password or a token.*saves no rule/);
  assert.equal(noRuleNote(a.permission.noRule, "session"), "");
  // A call one rule cannot cover saves none in either place.
  assert.match(noRuleNote("call", "session"), /one rule cannot cover this call/);
  assert.match(noRuleNote("call", "global"), /one rule cannot cover this call/);
  assert.equal(noRuleNote(b.permission.noRule, "global"), "");
});

test("buildView folds a tool-calling turn", () => {
  const v = buildView([
    at(1, "turn_started", {}),
    at(2, "user_message_chunk", { content: { type: "text", text: "fix it" } }),
    at(3, "agent_thought_chunk", { content: { type: "text", text: "hm " } }),
    at(4, "agent_thought_chunk", { content: { type: "text", text: "ok" } }),
    at(5, "agent_message_chunk", { content: { type: "text", text: "Let me " } }),
    at(6, "agent_message_chunk", { content: { type: "text", text: "look." } }),
    at(7, "usage_update", { inputTokens: 10, outputTokens: 5 }),
    at(8, "tool_call", { toolCallId: "c1", title: "Write a.go", kind: "edit", status: "pending", tool: "write_file" }),
    at(9, "permission_requested", { requestId: "r1", toolCallId: "c1", options: [{ optionId: "allow_once", name: "Allow once", kind: "allow_once" }] }),
  ]);
  assert.deepEqual(v.items.map((i) => i.kind), ["user", "thought", "agent", "tool"]);
  assert.equal((v.items[1] as any).text, "hm ok");
  assert.equal((v.items[2] as any).text, "Let me look.");
  assert.equal(awaitingDecision(v.items[3]), true);
  assert.equal(v.running, true);

  const v2 = buildView([
    at(8, "tool_call", { toolCallId: "c1", title: "Write a.go", kind: "edit", status: "pending" }),
    at(9, "permission_requested", { requestId: "r1", toolCallId: "c1", options: [{ optionId: "allow_once" }] }),
    at(10, "permission_decided", { requestId: "r1", toolCallId: "c1", outcome: "allowed", actor: "user" }),
    at(11, "tool_call_update", { toolCallId: "c1", status: "completed", content: [{ type: "diff", path: "a.go", oldText: "", newText: "x" }] }),
    at(12, "usage_update", { inputTokens: 20, outputTokens: 1, cacheReadTokens: 7 }),
    at(13, "turn_ended", { stopReason: "end_turn" }),
  ]);
  const tool = v2.items[0] as any;
  assert.equal(tool.status, "completed");
  assert.equal(tool.permission.decided.outcome, "allowed");
  assert.equal(awaitingDecision(tool), false);
  assert.equal(v2.usage.inputTokens, 20);
  assert.equal(v2.usage.cacheReadTokens, 7);
  assert.equal(v2.running, false);
});

test("lineDiff trims common lines to context", () => {
  const d = lineDiff("a\nb\nc\nd\ne\nf", "a\nb\nc\nX\ne\nf", 1);
  assert.deepEqual(d.map((l) => l.sign + l.text), [" c", "-d", "+X", " e"]);
  assert.deepEqual(lineDiff("", "new\n").map((l) => l.sign + l.text), ["+new"]);
});

test("a card's diff shows what a line hides, and no mark for Windows line endings", () => {
  const shown = (oldText: string, newText: string) => shownDiff(oldText, newText).map((l) => l.sign + l.text);
  assert.deepEqual(shown("a\n", "a\nif (ok\u202e) \u200bx\n"), [" a", "+if (ok⟦U+202E⟧) ⟦U+200B⟧x"]);
  assert.deepEqual(shown("a\r\nb\r\n", "a\r\nc\td\r\n"), [" a", "-b", "+c\td"]);
  assert.deepEqual(shown("", "one\r\ntwo"), ["+one", "+two"]);
  // A change of the line endings themselves is not hidden, nor a return within a line.
  assert.deepEqual(shown("a\n", "a\r\n"), ["-a", "+a⟦U+000D⟧"]);
  assert.deepEqual(shown("", "rm x\recho\r\n"), ["+rm x⟦U+000D⟧echo"]);
});

test("buildView keeps the latest git state", () => {
  const v = buildView([
    at(1, "git_state", { repo: true, branch: "main", head: "a", dirty: 0, baseCommit: "a" }),
    at(2, "git_state", { repo: true, branch: "main", head: "a", dirty: 3, baseCommit: "a" }),
  ]);
  assert.equal(v.git?.dirty, 3);
  assert.equal(buildView([]).git, null);
});

test("buildView attaches mentioned files to the user message", () => {
  const v = buildView([
    at(1, "user_message_chunk", { content: { type: "text", text: "fix @a.go" } }),
    at(2, "user_message_chunk", { content: { type: "resource_link", uri: "file:///r/a.go", name: "a.go" } }),
  ]);
  assert.equal(v.items.length, 1);
  assert.deepEqual(v.items[0].kind === "user" && v.items[0].files, ["a.go"]);
});

test("panelData lists approvals and finished edits", () => {
  const v = buildView([
    at(1, "tool_call", { toolCallId: "c1", title: "Write a.go", kind: "edit", status: "pending" }),
    at(2, "permission_requested", { requestId: "r1", toolCallId: "c1", options: [{ optionId: "allow_once" }] }),
    at(3, "permission_decided", { requestId: "r1", toolCallId: "c1", outcome: "allowed", actor: "user" }),
    at(4, "tool_call_update", { toolCallId: "c1", status: "completed", content: [{ type: "diff", path: "a.go", oldText: "", newText: "x" }] }),
    at(5, "tool_call", { toolCallId: "c2", title: "Edit a.go", kind: "edit", status: "pending" }),
    at(6, "permission_decided", { requestId: "r2", toolCallId: "c2", outcome: "allowed", actor: "mode" }),
    at(7, "tool_call_update", { toolCallId: "c2", status: "completed", content: [{ type: "diff", path: "a.go", oldText: "x", newText: "y" }] }),
    at(8, "tool_call", { toolCallId: "c3", title: "Write b.go", kind: "edit", status: "pending", content: [{ type: "diff", path: "b.go", newText: "z" }] }),
    at(9, "permission_requested", { requestId: "r3", toolCallId: "c3", options: [{ optionId: "allow_once" }] }),
    at(10, "turn_ended", { stopReason: "end_turn" }),
  ]);
  const p = panelData(v);
  assert.deepEqual(p.pending.map((t) => t.toolCallId), ["c3"]);
  assert.deepEqual(p.decided.map((t) => t.toolCallId), ["c1"]);
  assert.deepEqual(p.changes, [{ path: "a.go", edits: 2, lastToolCallId: "c2" }]);
  assert.equal(p.turns, 1);
});

test("buildView keeps the latest advertised commands", () => {
  const cmd = (seq: number, names: string[]): TranscriptEvent => ({
    ...ev(seq, { availableCommands: names.map((name) => ({ name, description: "" })) }),
    type: "available_commands_update",
  });
  assert.deepEqual(buildView([]).commands, []);
  assert.deepEqual(
    buildView([cmd(1, ["a", "b"]), cmd(2, ["review"])]).commands.map((c) => c.name),
    ["review"],
  );
});

const typed = (seq: number, type: string, data: unknown): TranscriptEvent => ({ ...ev(seq, data), type });

test("buildView keeps an agent's context report out of the calls, and its window for later calls", () => {
  const v = buildView([
    typed(1, "usage_update", { inputTokens: 5, cacheReadTokens: 100, contextTokens: 105, model: "m" }),
    typed(2, "usage_update", { contextTokens: 150, contextWindow: 1000 }),
    typed(3, "usage_update", { inputTokens: 5, cacheReadTokens: 200, contextTokens: 205, model: "m" }),
  ]);
  assert.equal(v.calls.length, 2);
  assert.equal(v.usage.inputTokens, 10);
  assert.deepEqual(v.context, { tokens: 205, window: 1000 });
});

test("buildView says when a call sent the whole context again", () => {
  const notes = (events: ReturnType<typeof typed>[]) => buildView(events).items.filter((i) => i.kind === "cache_resend");
  const call = (seq: number, read: number, write: number) => typed(seq, "usage_update", { inputTokens: 2, cacheReadTokens: read, cacheWriteTokens: write, contextTokens: 2 + read + write, model: "m" });
  const seen = notes([call(1, 0, 90_000), call(2, 90_000, 500), call(3, 0, 91_000)]);
  assert.equal(seen.length, 1);
  assert.ok(seen[0].kind === "cache_resend" && seen[0].tokens === 91_000);
  // A compaction replaces the context, so what follows it is no resend.
  const compaction = typed(2, "compaction_update", { status: "completed", reason: "auto", contextTokens: 90_000, afterTokens: 80_000, summary: "s" });
  assert.equal(notes([call(1, 90_000, 500), compaction, call(3, 0, 89_000)]).length, 0);
  // Old transcripts have no context figures, and their totals may be of whole turns.
  assert.equal(notes([typed(1, "usage_update", { inputTokens: 2, cacheWriteTokens: 90_000 }), typed(2, "usage_update", { inputTokens: 2, cacheWriteTokens: 91_000 })]).length, 0);
});

test("buildView tracks the context and records compactions", () => {
  const v = buildView([
    typed(1, "usage_update", { inputTokens: 10, outputTokens: 1, contextTokens: 850, contextWindow: 1000 }),
    typed(2, "compaction_update", { status: "started", reason: "auto", contextTokens: 850 }),
    typed(3, "compaction_update", { status: "completed", reason: "auto", contextTokens: 850, afterTokens: 40, summary: "did things" }),
  ]);
  assert.deepEqual(v.context, { tokens: 40, window: 1000 });
  const c = v.items.find((i) => i.kind === "compaction");
  assert.ok(c && c.kind === "compaction" && c.summary === "did things" && c.before === 850);
});

test("buildView ties checkpoints to user messages and dims rewound turns", () => {
  const text = (t: string) => ({ content: { type: "text", text: t } });
  const v = buildView([
    typed(1, "checkpoint", { commit: "a", historyLen: 0 }),
    typed(2, "user_message_chunk", text("first")),
    typed(3, "agent_message_chunk", text("one")),
    typed(4, "checkpoint", { commit: "b", historyLen: 2 }),
    typed(5, "user_message_chunk", text("second")),
    typed(6, "agent_message_chunk", text("two")),
    typed(7, "rewind", { checkpointSeq: 4, commit: "b", saved: "c", context: true }),
  ]);
  const users = v.items.filter((i) => i.kind === "user");
  assert.deepEqual(
    users.map((u) => (u.kind === "user" ? [u.text, u.checkpointSeq, !!u.rewound] : null)),
    [
      ["first", 1, false],
      ["second", 4, true],
    ],
  );
  assert.equal(v.items.find((i) => i.kind === "agent" && i.text === "two")?.rewound, true);
  assert.equal(v.items.find((i) => i.kind === "agent" && i.text === "one")?.rewound, undefined);
});

test("buildView records each model call with its model, per turn", () => {
  const v = buildView([
    at(1, "usage_update", { inputTokens: 10, outputTokens: 1, providerId: "p", model: "big" }),
    at(2, "usage_update", { inputTokens: 20, outputTokens: 2 }),
    at(3, "turn_ended", { stopReason: "end_turn" }),
    at(4, "model_changed", { providerId: "q", model: "small" }),
    at(5, "usage_update", { inputTokens: 30, outputTokens: 3 }),
    at(6, "turn_ended", { stopReason: "end_turn" }),
  ]);
  assert.deepEqual(
    v.calls.map((c) => `${c.providerId}/${c.model}/${c.inputTokens}`),
    ["p/big/10", "//20", "q/small/30"],
  );
  const ends = v.items.filter((i) => i.kind === "turn_end");
  assert.deepEqual(ends.map((e) => (e.kind === "turn_end" ? e.calls.length : -1)), [2, 1]);
  assert.equal(v.usage.inputTokens, 60);
});

test("buildView says when the token optimizer changes", () => {
  const v = buildView([at(1, "optimizer_changed", { optimizer: "rtk", name: "RTK" }), at(2, "optimizer_changed", { optimizer: "", name: "" })]);
  assert.deepEqual(
    v.items.map((i) => (i.kind === "notice" ? i.message : i.kind)),
    ["Token optimizer set to RTK. It applies from the next command.", "Token optimizer turned off."],
  );
});

test("buildView shows hooks that blocked or failed, not those that passed", () => {
  const v = buildView([
    at(1, "hook_ran", { event: "pre_tool_use", tool: "shell", command: "./check.sh", exitCode: 0 }),
    at(2, "hook_ran", { event: "pre_tool_use", tool: "shell", command: "./check.sh", exitCode: 2, blocked: true, stderr: "no curl\n" }),
    at(3, "hook_ran", { event: "post_tool_use", tool: "write_file", command: "fmt", exitCode: 1 }),
    at(4, "hook_ran", { event: "session_start", command: "sleep 99", exitCode: -1, timedOut: true }),
  ]);
  assert.deepEqual(
    v.items.map((i) => (i.kind === "notice" ? i.message : i.kind)),
    [
      "The pre_tool_use hook for shell blocked it: no curl",
      "The post_tool_use hook for write_file failed with exit code 1 (fmt).",
      "The session_start hook timed out (sleep 99).",
    ],
  );
});

test("buildView marks messages a rewind can no longer cut the context back to", () => {
  const v = buildView([
    at(1, "checkpoint", { commit: "a", historyLen: 0 }),
    at(2, "user_message_chunk", { content: { type: "text", text: "first" } }),
    at(3, "history_message", { index: 0, reset: true, message: {} }),
    at(4, "checkpoint", { commit: "b", historyLen: 1 }),
    at(5, "user_message_chunk", { content: { type: "text", text: "second" } }),
  ]);
  const users = v.items.filter((i) => i.kind === "user");
  assert.deepEqual(users.map((u) => u.kind === "user" && !!u.filesOnly), [true, false]);
});

test("an opened pull request shows in the conversation (SES-011)", () => {
  const v = buildView([
    { ...ev(1, { url: "https://github.com/acme/app/pull/7", title: "Add the feature", base: "main", head: "feature", draft: true }), type: "pull_request" },
  ]);
  assert.deepEqual(
    v.items.map((i) => (i.kind === "pull_request" ? [i.url, i.title, i.base, i.head, i.draft] : i.kind)),
    [["https://github.com/acme/app/pull/7", "Add the feature", "main", "feature", true]],
  );
});

test("a tool call's later title and input replace the first ones", () => {
  const v = buildView([
    { ...ev(1, { toolCallId: "t1", title: "Terminal", tool: "shell", kind: "execute", status: "pending", rawInput: {} }), type: "tool_call" },
    { ...ev(2, { toolCallId: "t1", title: "git status --short", rawInput: { command: "git status --short" } }), type: "tool_call_update" },
    { ...ev(3, { toolCallId: "t1", status: "completed" }), type: "tool_call_update" },
  ]);
  const t = v.items.find((i) => i.kind === "tool");
  assert.ok(t && t.kind === "tool");
  assert.equal(t.title, "git status --short");
  assert.deepEqual(t.input, { command: "git status --short" });
  assert.equal(t.status, "completed");
});

test("the optimizer's name stays on a tool call when its output arrives (HRN-019)", () => {
  const v = buildView([
    { ...ev(1, { toolCallId: "t1", title: "Terminal", tool: "shell", kind: "execute", status: "pending", rawInput: {} }), type: "tool_call" },
    { ...ev(2, { toolCallId: "t1", via: "RTK" }), type: "tool_call_update" },
    { ...ev(3, { toolCallId: "t1", status: "completed", content: [{ type: "content", content: { type: "text", text: "* main" } }] }), type: "tool_call_update" },
  ]);
  const t = v.items.find((i) => i.kind === "tool");
  assert.ok(t && t.kind === "tool");
  assert.equal(t.via, "RTK");
});

test("an imported message can start with its picture (SES-020)", () => {
  const v = buildView([
    { ...ev(1, { content: { type: "image", uri: "attachment:a.png", mimeType: "image/png" } }), type: "user_message_chunk" },
    { ...ev(2, { content: { type: "image", uri: "not-ours", mimeType: "image/png" } }), type: "user_message_chunk" },
  ]);
  const users = v.items.filter((i) => i.kind === "user");
  assert.equal(users.length, 1);
  assert.deepEqual(users[0].kind === "user" ? users[0].images : [], [{ name: "a.png", mimeType: "image/png" }]);
});

test("pictures the user attached join their message (SES-015)", () => {
  const view = buildView([
    { v: 1, seq: 1, ts: "2026-10-31T10:00:00Z", sid: "s", type: "user_message_chunk", data: { content: { type: "text", text: "what is this?" } } },
    { v: 1, seq: 2, ts: "2026-10-31T10:00:00Z", sid: "s", type: "user_message_chunk", data: { content: { type: "image", uri: "attachment:ab.png", mimeType: "image/png" } } },
    { v: 1, seq: 3, ts: "2026-10-31T10:00:00Z", sid: "s", type: "user_message_chunk", data: { content: { type: "image", uri: "https://example.com/x.png" } } },
  ]);
  const user = view.items.find((i) => i.kind === "user");
  assert.ok(user && user.kind === "user");
  assert.deepEqual(user.images, [{ name: "ab.png", mimeType: "image/png" }]);
});

test("a project's check is one card after the turn, and the session runs until it is over (HRN-024)", () => {
  const ev = (seq: number, type: string, data: object) => ({ v: 1, seq, ts: "2026-12-25T10:00:00Z", sid: "s", type, data });
  const begun = [ev(1, "turn_started", {}), ev(2, "turn_ended", { stopReason: "end_turn", checking: true })];
  assert.equal(buildView(begun).running, true);
  const running = buildView([...begun, ev(3, "turn_check", { status: "running", command: "make test" })]);
  assert.equal(running.running, true);
  assert.deepEqual(
    running.items.map((i) => (i.kind === "check" ? i.status : i.kind)),
    ["turn_end", "running"],
  );
  const failed = buildView([...begun, ev(3, "turn_check", { status: "running", command: "make test" }), ev(4, "turn_check", { status: "failed", command: "make test", exitCode: 2, durationMs: 1500, output: "--- FAIL" }), ev(5, "session_status", { status: "idle" })]);
  assert.equal(failed.running, false);
  const card = failed.items.filter((i) => i.kind === "check");
  assert.equal(card.length, 1);
  assert.ok(card[0].kind === "check" && card[0].status === "failed" && card[0].exitCode === 2 && card[0].output === "--- FAIL" && card[0].key === "3");
  // A failure that goes back to the agent keeps the session at work, and what the app
  // sent is told from the user's (via).
  const round = buildView([
    ...begun,
    ev(3, "turn_check", { status: "running", command: "make test" }),
    ev(4, "turn_check", { status: "failed", command: "make test", exitCode: 2, rounds: 3, sent: "round" }),
    ev(5, "turn_started", {}),
    ev(6, "user_message_chunk", { content: { type: "text", text: "Note from FreeLoop" }, via: "check" }),
  ]);
  assert.equal(round.running, true);
  assert.deepEqual(
    round.items.map((i) => (i.kind === "check" ? [i.status, i.sent, i.round, i.rounds] : i.kind === "user" ? i.via : i.kind)),
    ["turn_end", ["failed", "round", 0, 3], "check"],
  );
  // What is said while it runs, as Stop does, comes between its start and its end.
  const stopped = buildView([...begun, ev(3, "turn_check", { status: "running", command: "make test" }), ev(4, "notice", { message: "You stopped the check." }), ev(5, "turn_check", { status: "stopped", command: "make test" })]);
  assert.deepEqual(
    stopped.items.map((i) => (i.kind === "check" ? i.status : i.kind)),
    ["turn_end", "stopped", "notice"],
  );
  // A turn that changed nothing ran no check, and shows none.
  const quiet = buildView([...begun, ev(3, "turn_check", { status: "unchanged", command: "make test" }), ev(4, "session_status", { status: "idle" })]);
  assert.deepEqual(
    quiet.items.map((i) => i.kind),
    ["turn_end"],
  );
  assert.equal(quiet.running, false);
});

test("switching the check off and on is said in the conversation (HRN-024)", () => {
  const ev = (seq: number, off: boolean) => ({ v: 1, seq, ts: "2026-12-25T10:00:00Z", sid: "s", type: "check_changed", data: { off } });
  assert.deepEqual(
    buildView([ev(1, true), ev(2, false)]).items.map((i) => (i.kind === "notice" ? i.message.slice(0, 28) : i.kind)),
    ["The project's check is off f", "The project's check is on ag"],
  );
});

test("an environment says when it is ready or unhealthy, not when its start was ended (ENV-007)", () => {
  const ev = (seq: number, data: object) => ({ v: 1, seq, ts: "2026-12-29T10:00:00Z", sid: "s", type: "env_health", data });
  assert.deepEqual(
    buildView([ev(1, { status: "ended", detail: "" }), ev(2, { status: "healthy" }), ev(3, { status: "unhealthy", detail: "no database" })]).items.map((i) => (i.kind === "notice" ? [i.message, i.warn] : i.kind)),
    [
      ["Environment ready.", false],
      ["Environment unhealthy: no database", true],
    ],
  );
});

test("the worktree setup is one card that follows its run (SES-016)", () => {
  const ev = (seq: number, data: object) => ({ v: 1, seq, ts: "2026-10-31T10:00:00Z", sid: "s", type: "worktree_setup", data });
  const v = buildView([
    ev(1, { status: "running", command: "npm install" }),
    ev(2, { status: "failed", command: "npm install", error: "exit 1", output: "npm ERR!" }),
    ev(3, { status: "skipped" }),
  ]);
  const cards = v.items.filter((i) => i.kind === "setup");
  assert.equal(cards.length, 1);
  assert.ok(cards[0].kind === "setup" && cards[0].status === "skipped" && cards[0].command === "npm install");
  assert.equal(v.setup, "skipped");
  const retried = buildView([ev(1, { status: "failed", error: "x" }), ev(2, { status: "running" }), ev(3, { status: "done", copied: [".env"] })]);
  assert.deepEqual(
    retried.items.map((i) => (i.kind === "setup" ? i.status : "")),
    ["failed", "done"],
  );
});

test("the latest plan from any harness is the to-do list (HRN-017)", () => {
  const ev = (seq: number, data: object) => ({ v: 1, seq, ts: "2026-11-01T10:00:00Z", sid: "s", type: "plan", data });
  const v = buildView([
    ev(1, { entries: [{ content: "old", status: "pending" }] }),
    ev(2, { entries: [{ content: "read", status: "completed", priority: "high" }, { content: "write", status: "in_progress" }, { bad: 1 }] }),
  ]);
  assert.deepEqual(v.plan, [
    { content: "read", status: "completed" },
    { content: "write", status: "in_progress" },
  ]);
  assert.deepEqual(buildView([]).plan, []);
});

test("commands the sandbox ran stay out of the decided list (ENV-009)", () => {
  const evs = [
    { type: "tool_call", data: { toolCallId: "a", title: "go test", status: "completed", kind: "execute", tool: "shell" } },
    { type: "permission_decided", data: { toolCallId: "a", requestId: "r1", outcome: "allowed", actor: "sandbox" } },
    { type: "tool_call", data: { toolCallId: "b", title: "npm install", status: "completed", kind: "execute", tool: "shell" } },
    { type: "permission_decided", data: { toolCallId: "b", requestId: "r2", outcome: "allowed", actor: "user" } },
  ].map((e, i) => ({ ...e, seq: i + 1, sessionId: "s", at: "" }));
  const data = panelData(buildView(evs as never));
  assert.deepEqual(data.decided.map((i) => i.toolCallId), ["b"]);
});

test("toolRuns groups finished calls and leaves out what the user must see", () => {
  const tool = (key: string, extra: Record<string, unknown> = {}) => ({ kind: "tool", key, status: "completed", tool: "shell", ...extra }) as unknown as Item;
  const agent = (key: string) => ({ kind: "agent", key, text: "x" }) as unknown as Item;
  const shape = (items: Item[]) => toolRuns(items).map((r) => r.items.map((i) => i.key).join(""));
  assert.deepEqual(shape([tool("a"), tool("b"), agent("c"), tool("d"), tool("e"), tool("f")]), ["ab", "c", "def"]);
  // Running, failed, refused, waiting and a plan each stand alone and break a run.
  assert.deepEqual(shape([tool("a"), tool("b", { status: "in_progress" }), tool("c")]), ["a", "b", "c"]);
  assert.deepEqual(shape([tool("a"), tool("b", { status: "failed" }), tool("c")]), ["a", "b", "c"]);
  assert.deepEqual(shape([tool("a"), tool("b", { permission: { requestId: "r", options: [], decided: { outcome: "denied" } } }), tool("c")]), ["a", "b", "c"]);
  assert.deepEqual(shape([tool("a"), tool("b", { permission: { requestId: "r", options: [{ optionId: "o" }] } }), tool("c")]), ["a", "b", "c"]);
  assert.deepEqual(shape([tool("a"), tool("b", { tool: "present_plan" }), tool("c")]), ["a", "b", "c"]);
  // An allowed call stays quiet.
  assert.deepEqual(shape([tool("a"), tool("b", { permission: { requestId: "r", options: [{ optionId: "o" }], decided: { outcome: "allowed" } } })]), ["ab"]);
});

const shell = (id: string, via?: string) => ({ kind: "tool", toolKind: "execute", toolCallId: id, via, content: [] }) as never;
const read = { kind: "tool", toolKind: "read", toolCallId: "r", content: [] } as never;
const set = (optimizer: string) => ({ kind: "notice", optimizer, message: "", warn: false }) as never;

test("an optimizer's count takes only shell commands from while it was on", () => {
  assert.deepEqual(optimizerCounts({ items: [shell("a"), set("rtk"), shell("b"), shell("c", "RTK"), read, set(""), shell("d")] }, false), { commands: 2, rewritten: 1 });
});

test("a session started with an optimizer counts from the start", () => {
  assert.deepEqual(optimizerCounts({ items: [shell("a", "RTK"), shell("b")] }, true), { commands: 2, rewritten: 1 });
  assert.deepEqual(optimizerCounts({ items: [shell("a"), set(""), shell("b")] }, false), { commands: 1, rewritten: 0 });
  assert.deepEqual(optimizerCounts({ items: [shell("a")] }, false), { commands: 0, rewritten: 0 });
});

test("a rewrite the content records counts too", () => {
  const item = { kind: "tool", toolKind: "execute", toolCallId: "a", content: [{ type: "terminal_output", via: "RTK" }] } as never;
  assert.deepEqual(optimizerCounts({ items: [item] }, true), { commands: 1, rewritten: 1 });
});


// SEC-014.
test("buildView lists what the policy held, named from the tool call's final title", () => {
  const v = buildView([
    at(1, "tool_call", { toolCallId: "a", tool: "shell", kind: "execute", title: "Terminal" }),
    at(2, "permission_requested", { requestId: "r1", toolCallId: "a", command: "git push", options: [] }),
    at(3, "permission_decided", { requestId: "r1", toolCallId: "a", outcome: "denied", actor: "user" }),
    at(4, "tool_call", { toolCallId: "b", tool: "read_file", kind: "read", title: "Read" }),
    at(5, "tool_call_update", { toolCallId: "b", title: "Read secrets.env" }),
    at(6, "permission_decided", { requestId: "r2", toolCallId: "b", outcome: "denied", actor: "rule", reason: "deny read (global rule)" }),
    at(7, "permission_decided", { requestId: "r3", toolCallId: "gone", outcome: "denied", actor: "protected_path", reason: "~/.ssh is protected" }),
    at(8, "mode_refused", { from: "plan", to: "bypass" }),
    // None of these held anything.
    at(9, "permission_requested", { requestId: "f1", form: { server: "s" }, options: [] }),
    at(10, "permission_decided", { requestId: "f1", outcome: "denied", actor: "user" }),
    at(11, "permission_decided", { requestId: "r4", toolCallId: "a", outcome: "allowed", actor: "user" }),
    at(12, "permission_decided", { requestId: "r5", toolCallId: "a", outcome: "cancelled", actor: "user" }),
  ]);
  assert.deepEqual(
    v.held.map((h) => [h.seq, h.kind, h.what]),
    [
      [1, "user", "git push"],
      [4, "rule", "Read secrets.env"],
      [7, "protected_path", "~/.ssh is protected"],
      [8, "mode_change", "plan to bypass"],
    ],
  );
  assert.equal(v.held[1].reason, "deny read (global rule)");
  const notice = v.items.find((i) => i.key === "8");
  assert.ok(notice?.kind === "notice" && notice.message.includes("from plan to bypass on its own"));
});

test("buildView holds nothing in a session that was never stopped", () => {
  assert.deepEqual(buildView([at(1, "turn_started", {})]).held, []);
});

test("a stuck session says why and where it could go on, until a turn starts or it continues elsewhere", () => {
  const stuck = { reason: "tool_failures", detail: "shell failed 3 times in a row", profileId: "fb", profileName: "Fallback" };
  let v = buildView([at(1, "turn_started", {}), at(2, "stuck", stuck)]);
  assert.equal(v.stuck?.profileName, "Fallback");
  assert.ok(v.items.some((i) => i.kind === "notice" && i.message.includes("shell failed 3 times")));
  v = buildView([at(1, "turn_started", {}), at(2, "stuck", stuck), at(3, "turn_started", {})]);
  assert.equal(v.stuck, null);
  v = buildView([at(1, "stuck", stuck), at(2, "handed_off", { toSessionId: "s2", toTitle: "Next", profileName: "Fallback" })]);
  assert.equal(v.stuck, null);
  assert.ok(v.items.some((i) => i.kind === "notice" && i.message === 'Continued in "Next" on Fallback.'));
});

test("a dismissed stuck banner goes, its notice stays, and the next stuck event shows again (HRN-020)", () => {
  const stuck = { reason: "tool_failures", detail: "shell failed 3 times in a row" };
  let v = buildView([at(1, "turn_started", {}), at(2, "stuck", stuck), at(3, "stuck_dismissed", { stuckSeq: 2 })]);
  assert.equal(v.stuck, null);
  assert.ok(v.items.some((i) => i.kind === "notice" && i.message.includes("shell failed 3 times")));
  // Stuck again, in the same turn or a later one: the banner is back.
  v = buildView([at(1, "turn_started", {}), at(2, "stuck", stuck), at(3, "stuck_dismissed", { stuckSeq: 2 }), at(4, "stuck", { reason: "rewinds", detail: "2 rewinds in one turn" })]);
  assert.equal(v.stuck?.detail, "2 rewinds in one turn");
  assert.equal(v.stuck?.seq, 4);
  // A dismissal answers the stuck event it names, not one said after it.
  v = buildView([at(1, "stuck", stuck), at(2, "stuck", { reason: "rewinds", detail: "2 rewinds in one turn" }), at(3, "stuck_dismissed", { stuckSeq: 1 })]);
  assert.equal(v.stuck?.reason, "rewinds");
});

test("a to-do list finished in an earlier turn does not come back with the next one (HRN-017)", () => {
  const plan = (seq: number, status: string) => at(seq, "plan", { entries: [{ content: "a", status }, { content: "b", status }] });
  // Finished two turns ago: a new turn does not show it.
  let v = buildView([at(1, "turn_started", {}), plan(2, "completed"), at(3, "turn_ended", { stopReason: "end_turn" }), at(4, "turn_started", {})]);
  assert.equal(v.planThisTurn, false);
  // Updated in the turn that runs: it shows, finished or not.
  v = buildView([at(1, "turn_started", {}), plan(2, "completed")]);
  assert.equal(v.planThisTurn, true);
  v = buildView([at(1, "turn_started", {}), plan(2, "pending"), at(3, "turn_ended", { stopReason: "end_turn" }), at(4, "turn_started", {})]);
  assert.equal(v.planThisTurn, false);
});


test("what the model sees is kept, and never shows in the conversation", () => {
  const ctx = (seq: number, purpose: string, system: string): TranscriptEvent => ({ ...ev(seq, { purpose, model: "m", system, tools: [{ name: "read_file", description: "Read" }] }), type: "model_context" });
  const view = buildView([ctx(1, "turn", "one"), ctx(2, "turn", "two"), ctx(3, "commit_message", "commits")]);
  assert.deepEqual(
    view.modelContext.map((c) => [c.purpose, c.system]),
    [
      ["turn", "one"],
      ["turn", "two"],
      ["commit_message", "commits"],
    ],
  );
  assert.equal(view.items.length, 0);
});

test("a workflow stage starting is an item of its own (WFL-008)", () => {
  const e = (seq: number, type: string, data: object) => ({ v: 1, seq, ts: "2026-11-08T10:00:00Z", sid: "s", type, data });
  const v = buildView([e(1, "workflow_stage", { workflow: "w", command: "prd", title: "Write the PRD", kind: "prompt" }), e(2, "workflow_stage", { workflow: "w", command: "go", kind: "prompt" })]);
  assert.deepEqual(
    v.items.map((i) => (i.kind === "stage" ? `${i.command}:${i.title}` : i.kind)),
    ["prd:Write the PRD", "go:/go"],
  );
});

// HRN-026: a turn the agent began by itself has no message that says why, so the conversation
// says it. The session is at work until its end, as in any turn.
test("a turn the agent began by itself says so", () => {
  const events = [
    at(1, "turn_started", {}),
    at(2, "user_message_chunk", { content: { type: "text", text: "Run the tests." } }),
    at(3, "agent_message_chunk", { content: { type: "text", text: "They run." } }),
    at(4, "turn_ended", { stopReason: "end_turn" }),
    at(5, "turn_started", { own: true }),
    at(6, "agent_message_chunk", { content: { type: "text", text: "They pass." } }),
  ];
  const v = buildView(events);
  assert.equal(v.running, true);
  assert.deepEqual(
    v.items.map((i) => (i.kind === "notice" ? `${i.message} ${i.warn}` : i.kind === "agent" ? i.text : i.kind)),
    ["user", "They run.", "turn_end", "The agent went on by itself. false", "They pass."],
  );
  assert.equal(buildView([...events, at(7, "turn_ended", { stopReason: "end_turn" })]).running, false);
});

// GUI-048: the app's own sentences in the conversation are written in the language in
// force; what they quote (a hook's event, a command, what it said) is shown as given.
test("the app's own words in the conversation follow the language", () => {
  setLanguage("de");
  try {
    const v = buildView([
      at(1, "optimizer_changed", { optimizer: "", name: "" }),
      at(2, "hook_ran", { event: "pre_tool_use", tool: "shell", command: "./check.sh", exitCode: 2, blocked: true, stderr: "no curl\n" }),
      at(3, "hook_ran", { event: "session_start", command: "sleep 99", exitCode: -1, timedOut: true }),
      at(4, "mode_refused", { from: "plan", to: "bypass" }),
      at(5, "effort_changed", { effort: "high" }),
      at(6, "tool_call", { toolCallId: "c" }),
      at(7, "error", {}),
      at(8, "notice", { message: "From the engine." }),
    ]);
    assert.deepEqual(
      v.items.map((i) => (i.kind === "notice" || i.kind === "error" ? i.message : i.kind === "tool" ? i.title : i.kind)),
      [
        "Token-Optimierer ausgeschaltet.",
        "Der Hook-Befehl pre_tool_use für shell hat blockiert: no curl",
        "Der Hook-Befehl session_start hat das Zeitlimit überschritten (sleep 99).",
        "Der Agent versuchte, den Modus eigenmächtig von plan auf bypass zu ändern; der Modus bleibt plan.",
        "Aufwand auf high gesetzt. Gilt ab dem nächsten Modellaufruf.",
        "Werkzeugaufruf",
        "Unbekannter Fehler",
        "From the engine.",
      ],
    );
    assert.equal(HELD_BY.user, "Manuell abgelehnt");
    assert.equal(HELD_BY.unknown, undefined);
    assert.match(hookFailedText("it timed out"), /^Rückfrage, weil ein prüfender Hook-Befehl nicht antwortete: it timed out\./);
  } finally {
    setLanguage("en");
  }
  assert.equal(HELD_BY.user, "You denied it");
});

// GUI-049: what the @ picker puts first, and what a command expects.
test("the files a session touched, the most recent first", () => {
  const e = (seq: number, type: string, data: unknown): TranscriptEvent => ({ v: 1, seq, ts: "2026-11-11T00:00:00Z", sid: "ses_1", type, data });
  const view = buildView([
    e(1, "user_message_chunk", { content: { type: "text", text: "look at @src/a.ts" } }),
    e(2, "user_message_chunk", { content: { type: "resource_link", name: "src/a.ts", uri: "file:///p/src/a.ts" } }),
    e(3, "tool_call", { toolCallId: "t1", tool: "read_file", locations: [{ path: "/p/src/b.ts" }] }),
    e(4, "tool_call", { toolCallId: "t2", tool: "edit_file", locations: [] }),
    e(5, "tool_call_update", { toolCallId: "t2", status: "completed", content: [{ type: "diff", path: "src/c.ts", newText: "x" }] }),
    e(6, "tool_call_update", { toolCallId: "t1", locations: [{ path: "/p/src/a.ts" }] }),
    e(7, "tool_call_update", { toolCallId: "unknown", locations: [{ path: "/p/ignored.ts" }] }),
  ]);
  assert.deepEqual(view.touched, ["/p/src/a.ts", "src/c.ts", "/p/src/b.ts", "src/a.ts"]);
});

test("a command keeps the hint its agent gives for its input", () => {
  const view = buildView([
    { v: 1, seq: 1, ts: "", sid: "ses_1", type: "available_commands_update", data: { availableCommands: [{ name: "review", description: "Review a PR", input: { hint: "pull request number" } }, { name: "plain", description: "" }] } },
  ]);
  assert.equal(view.commands[0].input?.hint, "pull request number");
  assert.equal(view.commands[1].input, undefined);
});

// A long session's cost (NFR-PERF-002, issues 040 and 044): what is measured prints, and
// a batch of new events folding in under 2 ms is a limit (the PRD's "numbers to meet").
import { longFixture, LONG_EVENTS, type FixtureShape } from "./longfixture.ts";

const ms = (f: () => void) => { const t = performance.now(); f(); return performance.now() - t; };

for (const shape of ["text", "tools"] as FixtureShape[]) {
  test(`timing: folding ${LONG_EVENTS} ${shape} events at once and in batches`, () => {
    const { events, lastError } = longFixture(shape);
    assert.equal(events.length, LONG_EVENTS);
    assert.ok(lastError > 0 && lastError < LONG_EVENTS * 0.7);

    // At once: the whole transcript in one fold, the way a session opens.
    let view = foldOnce(events);
    const once = ms(() => { view = foldOnce(events); });
    assert.ok(view.items.length > 0);

    // The last 2000 events through apply and the fold in batches, the way a window
    // gets them: one event at a time (a token) and fifty at a time (a busy frame).
    for (const size of [1, 50]) {
      const batches = size === 1 ? 1000 : 40;
      const start = LONG_EVENTS - batches * size;
      let tr = apply(emptyTranscript, events.slice(0, start)).transcript;
      viewOf(tr);
      const times: number[] = [];
      for (let i = 0; i < batches; i++) {
        const batch = events.slice(start + i * size, start + (i + 1) * size);
        times.push(ms(() => { tr = apply(tr, batch).transcript; viewOf(tr); }));
      }
      assert.equal(tr.lastSeq, LONG_EVENTS);
      assert.deepEqual(viewOf(tr).items, view.items);
      const mean = times.reduce((a, b) => a + b, 0) / batches;
      console.log(`fold ${shape}: at once ${once.toFixed(0)} ms (${((once * 1000) / LONG_EVENTS).toFixed(2)} us per event); a batch of ${size} at the end ${mean.toFixed(2)} ms (apply and view)`);
      // The limit is 2 ms; a loaded machine gets some room, since the timings vary by 30%.
      assert.ok(mean < 2, `a batch of ${size} took ${mean.toFixed(2)} ms on average`);
    }
  });

  test(`the ${shape} fixture folded in steps cut at random places equals the fold at once`, () => {
    const { events } = longFixture(shape, 20000);
    const once = foldOnce(events);
    let seed = 99;
    const rand = () => ((seed = (seed * 1103515245 + 12345) & 0x7fffffff) / 0x7fffffff);
    const cuts = Array.from({ length: 40 }, () => Math.floor(rand() * events.length)).sort((a, b) => a - b);
    assert.deepStrictEqual(stepped(events, cuts), once);
    // One at a time over the last stretch too, where the last turn's items still change.
    assert.deepStrictEqual(stepped(events, Array.from({ length: 300 }, (_, i) => events.length - 300 + i)), once);
  });
}

test("a tool call is found by its ID without a scan", () => {
  const e = (seq: number, type: string, data: unknown): TranscriptEvent => ({ v: 1, seq, ts: "", sid: "s", type, data });
  const calls = 30000;
  const events: TranscriptEvent[] = [];
  for (let i = 0; i < calls; i++) events.push(e(events.length + 1, "tool_call", { toolCallId: `c${i}`, tool: "read_file", status: "pending" }));
  // Updates to the earliest calls: a scan for each would cross the whole list.
  const updates = 20000;
  for (let i = 0; i < updates; i++) events.push(e(events.length + 1, "tool_call_update", { toolCallId: `c${i % 100}`, status: "completed" }));
  const took = ms(() => { foldOnce(events); });
  assert.ok(took < 400, `${updates} updates among ${calls} calls took ${took.toFixed(0)} ms`);
});

test("appending events does not copy the ones already held", () => {
  const first = apply(emptyTranscript, [ev(1), ev(2)]).transcript;
  const next = apply(first, [ev(3)]).transcript;
  assert.equal(next.events, first.events);
  assert.equal(first.length, 2);
  assert.deepEqual(viewOf(first).items.map((i) => i.key), ["1", "2"]);
  assert.deepEqual(viewOf(next).items.map((i) => i.key), ["1", "2", "3"]);
  // The shared empty transcript is never appended to, and an older transcript that
  // gets events copies before it does, so neither changes what another holds.
  assert.equal(emptyTranscript.events.length, 0);
  const other = apply(first, [ev(3, { message: "another" })]).transcript;
  assert.notEqual(other.events, next.events);
  assert.equal(next.events[2].data && (next.events[2].data as { message?: string }).message, undefined);
  assert.equal((viewOf(other).items[2] as { message: string }).message, "another");
  assert.equal((viewOf(next).items[2] as { message: string }).message, "");
});

test("an item that did not change is the same object in the next view", () => {
  const e = (seq: number, type: string, data: unknown): TranscriptEvent => ({ v: 1, seq, ts: "", sid: "s", type, data });
  const evs = [
    e(1, "user_message_chunk", { content: { type: "text", text: "go" } }),
    e(2, "tool_call", { toolCallId: "a", tool: "read_file", status: "completed" }),
    e(3, "tool_call", { toolCallId: "b", tool: "read_file", status: "completed" }),
    e(4, "agent_message_chunk", { content: { type: "text", text: "one" } }),
  ];
  let tr = apply(emptyTranscript, evs).transcript;
  const before = viewOf(tr);
  tr = apply(tr, [e(5, "agent_message_chunk", { content: { type: "text", text: " two" } })]).transcript;
  const after = viewOf(tr);
  assert.notEqual(after, before);
  assert.equal(after.items[0], before.items[0]);
  assert.equal(after.items[1], before.items[1]);
  assert.notEqual(after.items[3], before.items[3]);
  assert.equal((after.items[3] as { text: string }).text, "one two");
  assert.equal(after.runs[0], before.runs[0]);
  assert.equal(after.panel, before.panel);
  assert.equal(after.touched, before.touched);
  assert.equal(viewOf(tr), after);
});

test("a rewind, a history reset and a change of language still give the right view", () => {
  const e = (seq: number, type: string, data: unknown): TranscriptEvent => ({ v: 1, seq, ts: "", sid: "s", type, data });
  const user = (seq: number, text: string) => e(seq, "user_message_chunk", { content: { type: "text", text } });
  const evs = [
    e(1, "checkpoint", {}),
    user(2, "one"),
    e(3, "tool_call", { toolCallId: "t1", tool: "edit_file", status: "completed" }),
    e(4, "checkpoint", {}),
    user(5, "two"),
    e(6, "tool_call", { toolCallId: "t2", tool: "edit_file", status: "pending" }),
    e(7, "tool_call_update", { toolCallId: "t2", status: "completed" }),
  ];
  const users = (v: SessionView) => v.items.filter((i) => i.kind === "user").map((i) => [i.kind === "user" && i.filesOnly, !!i.rewound]);
  // A rewind to the second checkpoint dims what came after it, in the view already built.
  let tr = apply(emptyTranscript, evs).transcript;
  const early = viewOf(tr);
  assert.deepEqual(users(early), [[undefined, false], [undefined, false]]);
  tr = apply(tr, [e(8, "rewind", { checkpointSeq: 4, context: true })]).transcript;
  const rewound = viewOf(tr);
  assert.deepEqual(rewound.items.map((i) => !!i.rewound), [false, false, true, true, false]);
  assert.deepEqual(rewound.rewindable.map((i) => i.key), ["2"]);
  assert.equal(early.items[3].rewound, undefined, "the earlier view is not touched");
  // The rewind replaced the context, so the first message can restore files only.
  assert.equal(rewound.items[0].kind === "user" && rewound.items[0].filesOnly, true);
  // A history reset does the same to every earlier checkpoint, and a message after it is whole.
  tr = apply(tr, [e(9, "history_message", { reset: true }), e(10, "checkpoint", {}), user(11, "three")]).transcript;
  const reset = viewOf(tr);
  assert.deepEqual(reset.items.filter((i) => i.kind === "user").map((i) => i.kind === "user" && i.filesOnly), [true, true, undefined]);
  assert.deepStrictEqual(reset, foldOnce(tr.events));
  // A checkpoint followed by a reset and then its message: the message is files only at once.
  assert.equal(buildView([e(1, "checkpoint", {}), e(2, "history_message", { reset: true }), user(3, "late")]).items[0].kind === "user" && true, true);
  assert.equal((buildView([e(1, "checkpoint", {}), e(2, "history_message", { reset: true }), user(3, "late")]).items[0] as { filesOnly?: boolean }).filesOnly, true);

  // The app's own words follow the language: the same transcript is folded again.
  const effort = apply(emptyTranscript, [e(1, "effort_changed", { effort: "high" })]).transcript;
  const english = viewOf(effort);
  setLanguage("de");
  try {
    const german = viewOf(effort);
    assert.notDeepEqual((german.items[0] as { message: string }).message, (english.items[0] as { message: string }).message);
    assert.deepStrictEqual(german, foldOnce(effort.events));
    // Events that come afterwards are folded in the language in force.
    const more = apply(effort, [e(2, "effort_changed", { effort: "low" })]).transcript;
    assert.deepStrictEqual(viewOf(more), foldOnce(more.events));
  } finally {
    setLanguage("en");
  }
  assert.deepStrictEqual(viewOf(effort), english);
});

test("an image whose uri is not a string is left out, not thrown on", () => {
  for (const uri of [42, null, { a: 1 }, ["attachment:a.png"]]) {
    const { items } = buildView([{ ...ev(1, { content: { type: "image", uri, mimeType: "image/png" } }), type: "user_message_chunk" }]);
    assert.deepEqual(items.filter((i) => i.kind === "user"), []);
  }
});

// Issue 046: a long session opens with its last events and gets what came before a page
// at a time, read back from its start and put in front once all are in. That gives the
// view of the whole session: the totals, the files of the right panel and a rewind's
// greyed range, which reaches back past where the end began, included.
test("a long session opened at its end and then given what came before equals the whole", () => {
  const base = longFixture("tools", 20000).events;
  const ts = base[base.length - 1].ts;
  const more = (type: string, data: unknown) => ({ v: 1, seq: base.length + extra.length + 1, ts, sid: base[0].sid, type, data }) as TranscriptEvent;
  const extra: TranscriptEvent[] = [];
  extra.push(more("rewind", { checkpointSeq: 15000, context: true }));
  extra.push(more("user_message", { text: "after the rewind" }));
  const events = [...base, ...extra];
  const whole = foldOnce(events);
  assert.ok(whole.items.some((i) => i.rewound && Number(i.key) < 18000), "the rewind reaches back before the end that opens");

  const TAIL = 2000;
  const end = events.slice(-TAIL);
  let tr = apply(transcriptFrom(end[0].seq), end).transcript;
  assert.equal(tr.firstSeq, events.length - TAIL + 1);
  assert.equal(tr.lastSeq, events.length);
  const partial = viewOf(tr);
  assert.ok(partial.items.length > 0 && partial.items.length < whole.items.length);
  // What it shows of the end is what the whole shows there, but for items begun before.
  const lastKey = whole.items[whole.items.length - 1].key;
  assert.deepEqual(partial.items[partial.items.length - 1], whole.items.find((i) => i.key === lastKey));

  // Read back a page at a time, as the window does, and put in front at once.
  const pages: TranscriptEvent[][] = [];
  for (let before = tr.firstSeq; before > 1; ) {
    const page = events.slice(Math.max(0, before - 1 - 5000), before - 1);
    pages.unshift(page);
    before = page[0].seq;
  }
  assert.ok(pages.every((p) => p.length <= 5000));
  tr = withEarlier(tr, pages.flat());
  assert.equal(tr.firstSeq, 1);
  const full = viewOf(tr);
  assert.deepStrictEqual(full, whole);
  assert.deepStrictEqual(panelData(full), panelData(whole));
  assert.deepEqual(full.usage, whole.usage);
  assert.deepEqual(full.items.filter((i) => i.rewound).map((i) => i.key), whole.items.filter((i) => i.rewound).map((i) => i.key));

  // A live event after it goes on from the end; one held already is not put in twice.
  const live = more("user_message", { text: "live" });
  tr = apply(tr, [live]).transcript;
  assert.equal(tr.lastSeq, live.seq);
  assert.equal(withEarlier(tr, events.slice(0, 10)), tr);
  assert.throws(() => withEarlier(apply(transcriptFrom(100), events.slice(99, 120)).transcript, events.slice(0, 50)), /in order/);
});


test("a notice that another session rewound the folder is said in the window's language (SES-014)", () => {
  const notice = { message: 'The session "Fix the build" rewound the files of this folder…', rewoundBy: { sessionId: "ses_2", title: "Fix the build" } };
  const text = () => (buildView([ev(1, notice)]).items[0] as { message: string }).message;
  const english = text();
  assert.ok(english.includes('"Fix the build"') && english.startsWith("The session"), english);
  setLanguage("de");
  try {
    assert.ok(text().includes("„Fix the build“"), text());
  } finally {
    setLanguage("en");
  }
  // A notice without it is shown as given.
  assert.equal((buildView([ev(1, { message: "as given" })]).items[0] as { message: string }).message, "as given");
});

// Issue 080: the engine marks a session running while it snapshots the files before a
// turn, so the view shows it working, with Stop, before the turn starts; a stop then
// ends it as any stopped turn ends.
test("a session running before its turn starts shows as running", () => {
  const starting = buildView([at(1, "session_status", { status: "idle" }), at(2, "session_status", { status: "running" })]);
  assert.equal(starting.running, true);
  const stopped = buildView([
    at(1, "session_status", { status: "running" }),
    at(2, "turn_started", {}),
    at(3, "user_message_chunk", { content: { type: "text", text: "go" } }),
    at(4, "notice", { message: "You stopped the turn." }),
    at(5, "turn_ended", { stopReason: "cancelled" }),
    at(6, "session_status", { status: "idle" }),
  ]);
  assert.equal(stopped.running, false);
  // A status of a session waiting inside its turn leaves it running.
  assert.equal(buildView([at(1, "turn_started", {}), at(2, "session_status", { status: "waiting_permission" })]).running, true);
  assert.equal(buildView([at(1, "session_status", { status: "running" }), at(2, "session_status", { status: "error" })]).running, false);
});

// GUI-052: the phone holds a session's last 2,000 events and reads no more, so Stop must
// not hang on the start of a turn that has more of them.
test("a turn longer than the end a viewer holds still shows as running", () => {
  const chunk = (seq: number) => at(seq, "agent_message_chunk", { content: { type: "text", text: "." } });
  const events = [at(1, "session_status", { status: "running" }), at(2, "turn_started", {}), ...Array.from({ length: 3000 }, (_, i) => chunk(i + 3))];
  const end = events.slice(-2000);
  const held = apply(transcriptFrom(end[0].seq), end).transcript;
  const runs = (rowStatus?: string, ...later: TranscriptEvent[]) => {
    const tr = apply(held, later).transcript;
    return turnRuns(viewOf(tr), tr.firstSeq, rowStatus);
  };
  assert.equal(viewOf(held).running, false, "its start is not among what is held");
  for (const status of ["running", "waiting_permission", "queued"]) assert.equal(runs(status), true, status);
  for (const status of ["idle", "error", "archived", undefined]) assert.equal(runs(status), false, status);
  // What the events say goes before the row, which comes a moment later.
  const next = held.lastSeq + 1;
  assert.equal(runs("idle", at(next, "session_status", { status: "waiting_permission" })), true);
  assert.equal(runs("running", at(next, "session_status", { status: "error" })), false);
  assert.equal(runs("running", at(next, "turn_ended", { stopReason: "end_turn" })), false);
  assert.equal(runs("idle", at(next, "turn_ended", { stopReason: "end_turn" }), at(next + 1, "turn_started", {})), true);
  // A session held whole goes by its events alone.
  assert.equal(turnRuns(viewOf(apply(emptyTranscript, events).transcript), 1, "idle"), true);
  assert.equal(turnRuns(viewOf(emptyTranscript), 1, "running"), false);
});

// Issue 081: the engine's marker for events it could not deliver is taken out of a
// batch, and said.
test("splitMissed takes out the marker of events the window missed", () => {
  const batch = [at(7, "notice", { message: "a" }), { v: 1, seq: 0, ts: "", sid: "", type: "events_missed", data: {} } as TranscriptEvent, at(8, "turn_ended", {})];
  const { events, missed } = splitMissed(batch);
  assert.equal(missed, true);
  assert.deepEqual(events.map((e) => e.seq), [7, 8]);
  const none = splitMissed([at(9, "notice", {})]);
  assert.equal(none.missed, false);
  assert.equal(none.events.length, 1);
});

// Issue 105 (SEC-003, GUI-017): a request nobody announced a tool call for.
const askOptions = [
  { optionId: "allow_once", name: "Allow once", kind: "allow_once" },
  { optionId: "reject_once", name: "Deny", kind: "reject_once" },
];
const unannounced = [
  at(1, "turn_started", {}),
  at(2, "permission_requested", { requestId: "r1", toolCallId: "acp-1", tool: "acp:execute", kind: "execute", title: "Run make test", command: "make test", options: askOptions }),
  at(3, "session_status", { status: "waiting_permission" }),
];

test("a permission request with no tool call gets a waiting card of its own", () => {
  // buildView folds at once and in steps, and wants the same view: live and on replay.
  const v = buildView(unannounced);
  assert.deepEqual(v.items.map((i) => i.kind), ["tool"]);
  const card = v.items[0] as any;
  assert.equal(awaitingDecision(card), true);
  assert.deepEqual([card.toolCallId, card.tool, card.toolKind, card.title, card.status], ["acp-1", "acp:execute", "execute", "Run make test", "pending"]);
  assert.equal(card.permission.command, "make test");
  assert.equal(card.permission.requestId, "r1");
  // The places that list what waits see it: the palette and the announcement read
  // view.waiting, the panel's Approvals tab panelData.
  assert.deepEqual(v.waiting.map((w) => w.toolCallId), ["acp-1"]);
  assert.deepEqual(panelData(v).pending.map((w) => w.toolCallId), ["acp-1"]);

  const file = buildView([
    at(1, "permission_requested", { requestId: "r2", toolCallId: "acp-2", tool: "acp:edit", kind: "edit", title: "Write notes.md", paths: ["/p/notes.md"], input: { path: "/p/notes.md" }, options: askOptions }),
  ]).items[0] as any;
  assert.deepEqual([file.title, file.toolKind, file.permission.paths, file.input], ["Write notes.md", "edit", ["/p/notes.md"], { path: "/p/notes.md" }]);

  // One that names no tool call at all is kept under its request.
  const bare = buildView([at(1, "permission_requested", { requestId: "r3", command: "ls", options: askOptions }), at(2, "permission_decided", { requestId: "r3", outcome: "allowed", actor: "user" })]);
  assert.equal(bare.items.length, 1);
  assert.equal(bare.waiting.length, 0);
  assert.equal((bare.items[0] as any).title, "ls");
});

test("the decision settles a request's own card", () => {
  const allowed = buildView([...unannounced, at(4, "permission_decided", { requestId: "r1", toolCallId: "acp-1", outcome: "allowed", actor: "user", optionId: "allow_once" })]);
  const a = allowed.items[0] as any;
  assert.equal(allowed.items.length, 1);
  assert.equal(awaitingDecision(a), false);
  assert.deepEqual([a.status, a.permission.decided.outcome, a.permission.decided.actor], ["completed", "allowed", "user"]);
  assert.equal(allowed.waiting.length, 0);
  assert.deepEqual(panelData(allowed).pending, []);
  assert.deepEqual(panelData(allowed).decided.map((w) => w.toolCallId), ["acp-1"]);

  const denied = buildView([...unannounced, at(4, "permission_decided", { requestId: "r1", toolCallId: "acp-1", outcome: "denied", actor: "user", reason: "no" })]);
  const d = denied.items[0] as any;
  assert.deepEqual([d.status, d.permission.decided.outcome, awaitingDecision(d)], ["failed", "denied", false]);
  assert.equal(denied.waiting.length, 0);
  assert.deepEqual(denied.held.map((h) => [h.kind, h.what]), [["user", "make test"]]);

  const cancelled = buildView([...unannounced, at(4, "permission_decided", { requestId: "r1", toolCallId: "acp-1", outcome: "cancelled", actor: "user" })]);
  assert.equal((cancelled.items[0] as any).status, "failed");
  assert.equal(cancelled.waiting.length, 0);
});

test("a tool call reported after its request joins the request's card", () => {
  const call = at(4, "tool_call", { toolCallId: "acp-1", tool: "acp:execute", kind: "execute", title: "make test", status: "in_progress", rawInput: { command: "make test" } });
  // While it still waits: one card, still waiting, now with the call's own words.
  const early = buildView([...unannounced, call]);
  assert.equal(early.items.length, 1);
  const e = early.items[0] as any;
  assert.deepEqual([e.title, e.status, e.input, awaitingDecision(e)], ["make test", "in_progress", { command: "make test" }, true]);
  assert.deepEqual(early.waiting.map((w) => w.permission?.requestId), ["r1"]);

  // After the answer: the decision stays on it, and the call's updates reach it.
  const late = buildView([
    ...unannounced,
    at(4, "permission_decided", { requestId: "r1", toolCallId: "acp-1", outcome: "allowed", actor: "user" }),
    { ...call, seq: 5 },
    at(6, "tool_call_update", { toolCallId: "acp-1", status: "completed" }),
  ]);
  assert.equal(late.items.length, 1);
  const l = late.items[0] as any;
  assert.deepEqual([l.title, l.status, l.permission.requestId, l.permission.decided.outcome], ["make test", "completed", "r1", "allowed"]);
  assert.equal(late.waiting.length, 0);

  // A call that is not a request's card is left as it was: a second call under an ID
  // already used is its own item.
  const twice = buildView([at(1, "tool_call", { toolCallId: "c", title: "one" }), at(2, "tool_call", { toolCallId: "c", title: "two" })]);
  assert.equal(twice.items.length, 2);
});

// Issue 146: Gemini CLI shows an edit's change in its first report of the call and says no
// more of it, so the card asked about a path alone.
test("the change in a tool call's first report shows, until an update brings another", () => {
  const change = { type: "diff", path: "/p/a.go", oldText: "one", newText: "two" };
  const call = at(1, "tool_call", { toolCallId: "g1", title: "Edit a.go", kind: "edit", status: "pending", content: [change] });
  const asked = at(2, "permission_requested", { requestId: "r1", toolCallId: "g1", kind: "edit", title: "Edit a.go", options: askOptions });
  const done = at(4, "tool_call_update", { toolCallId: "g1", status: "completed" });
  const waiting = buildView([call, asked]).items[0] as any;
  assert.deepEqual([waiting.content, awaitingDecision(waiting)], [[change], true]);
  // It counts as a changed file once the edit is done, not before.
  assert.deepEqual(panelData(buildView([call, asked])).changes, []);
  assert.deepEqual(panelData(buildView([call, asked, done])).changes, [{ path: "/p/a.go", edits: 1, lastToolCallId: "g1" }]);
  const written = { ...change, newText: "two, as written" };
  assert.deepEqual((buildView([call, at(4, "tool_call_update", { toolCallId: "g1", status: "completed", content: [written] })]).items[0] as any).content, [written]);

  // Asked before it is reported, what the request showed stays when the report says less.
  const input = { path: "/p/a.go", old_string: "one", new_string: "two" };
  const early = at(1, "permission_requested", { requestId: "r1", toolCallId: "g1", kind: "edit", title: "Edit a.go", input, options: askOptions });
  const joined = buildView([early, at(2, "tool_call", { toolCallId: "g1", title: "Edit a.go", kind: "edit" })]).items[0] as any;
  assert.deepEqual([joined.input, joined.content, awaitingDecision(joined)], [input, [], true]);

  // And so does what only the request says of a call reported without it, whichever came
  // first. What the report said of the call is not taken back.
  for (const rawInput of [undefined, {}]) {
    const bare = at(1, "tool_call", { toolCallId: "g1", title: "Edit a.go", kind: "edit", rawInput });
    assert.deepEqual((buildView([bare, { ...early, seq: 2 }]).items[0] as any).input, input);
    assert.deepEqual((buildView([early, { ...bare, seq: 2 }]).items[0] as any).input, input);
  }
  const more = { ...input, replace_all: true };
  const said = at(1, "tool_call", { toolCallId: "g1", title: "Edit a.go", kind: "edit", rawInput: more });
  assert.deepEqual((buildView([said, { ...early, seq: 2 }]).items[0] as any).input, more);
});

// GUI-006: a request may say more of a call than its report, such as a way out of the
// agent's own sandbox, or something else. The card has all that either says, and the
// request's word where they contradict each other, since that is what was judged.
test("a waiting card shows what was asked where the call's report says less or another thing", () => {
  const report = { command: "make", cwd: "/p" };
  const call = at(1, "tool_call", { toolCallId: "c1", title: "make", kind: "execute", rawInput: report });
  const asked = at(2, "permission_requested", { requestId: "r1", toolCallId: "c1", kind: "execute", title: "make", command: "make all", input: { command: "make all", outside: true }, options: askOptions });
  const again = (seq: number) => at(seq, "tool_call_update", { toolCallId: "c1", rawInput: report });
  const input = (...events: TranscriptEvent[]) => (buildView(events).items[0] as any).input;
  const both = { command: "make all", cwd: "/p", outside: true };
  assert.deepEqual(input(call, asked), both);
  assert.deepEqual(input({ ...asked, seq: 1 }, { ...call, seq: 2 }), both);
  // A report while it waits takes none of it back; after the answer it counts as any other.
  assert.deepEqual(input(call, asked, again(3)), both);
  const answered = at(3, "permission_decided", { requestId: "r1", toolCallId: "c1", outcome: "allowed", actor: "user" });
  assert.deepEqual(input(call, asked, answered, again(4)), report);
});

// Issue 107: the first item stayed waiting for good, since the answer went to the
// second: a dead card, first in its pane, that took the approval keys.
test("a tool call reported again while its request waits leaves no dead waiting card", () => {
  const events = [
    at(1, "tool_call", { toolCallId: "c", tool: "shell", title: "one", status: "pending" }),
    at(2, "permission_requested", { requestId: "r1", toolCallId: "c", command: "make test", options: askOptions }),
    at(3, "tool_call", { toolCallId: "c", tool: "shell", title: "two", status: "in_progress" }),
  ];
  const again = buildView(events);
  assert.equal(again.items.length, 1);
  const card = again.items[0] as any;
  assert.deepEqual([card.key, card.title, card.status, card.permission.requestId, awaitingDecision(card)], ["1", "two", "in_progress", "r1", true]);
  assert.deepEqual(again.waiting.map((w) => w.permission?.requestId), ["r1"]);

  // The answer reaches the one card, and nothing waits after it.
  const answered = buildView([...events, at(4, "permission_decided", { requestId: "r1", toolCallId: "c", outcome: "allowed", actor: "user" })]);
  assert.equal(answered.items.length, 1);
  assert.equal(answered.waiting.length, 0);
  assert.deepEqual(panelData(answered).pending, []);
  assert.equal(answered.items.filter(awaitingDecision).length, 0);

  // Once answered, a call under the same ID is its own item again, and none waits.
  const later = buildView([...events, at(4, "permission_decided", { requestId: "r1", toolCallId: "c", outcome: "allowed", actor: "user" }), at(5, "tool_call", { toolCallId: "c", title: "three" })]);
  assert.equal(later.items.length, 2);
  assert.equal(later.waiting.length, 0);
});

// HRN-025: what a subagent of the agent's own asks is in two transcripts. In that of the
// session it works for, the request has a card of its own that says who asks, whatever other
// call has its ID there; in its own it is on the call's card, as any request.
test("a subagent's request says who asks in the session it works for", () => {
  const asked = (sid: string, sessionId = "sub") => {
    const e = (seq: number, type: string, data: object) => ({ v: 1, seq, ts: "2026-12-29T10:00:00Z", sid, type, data });
    const by = { subagent: { sessionId, name: "Look around" } };
    const request = [
      e(1, "tool_call", { toolCallId: "t1", title: "Read a", kind: "read", status: "completed" }),
      e(2, "permission_requested", { requestId: "r1", toolCallId: "t1", tool: "acp:execute", title: "make test", kind: "execute", options: [{ optionId: "allow_once", name: "Allow once", kind: "allow_once" }], ...by }),
    ];
    return { waits: buildView(request), over: buildView([...request, e(3, "permission_decided", { requestId: "r1", toolCallId: "t1", outcome: "denied", actor: "user", reason: "not now", ...by })]) };
  };
  const lead = asked("lead");
  assert.deepEqual(
    lead.waits.items.map((i) => i.kind === "tool" && [i.toolCallId, i.title, i.status, i.permission?.asker]),
    [
      ["t1", "Read a", "completed", undefined],
      ["r1", "make test", "pending", { sessionId: "sub", name: "Look around" }],
    ],
  );
  assert.equal(lead.waits.waiting.length, 1);
  assert.equal(panelData(lead.waits).pending.length, 1);
  const card = lead.over.items[1] as Extract<Item, { kind: "tool" }>;
  assert.deepEqual([card.status, card.permission?.decided?.outcome, card.permission?.asker?.name], ["failed", "denied", "Look around"]);
  assert.equal(lead.over.waiting.length, 0);
  assert.deepEqual(
    lead.over.held.map((h) => [h.what, h.reason]),
    [["make test", "not now"]],
  );

  const own = asked("sub");
  assert.deepEqual(
    own.waits.items.map((i) => i.kind === "tool" && [i.toolCallId, i.permission?.requestId, i.permission?.asker]),
    [["t1", "r1", undefined]],
  );
  assert.equal(own.over.items.length, 1);

  // Without a session of its own, its calls are in the one it works for.
  const none = asked("lead", "");
  assert.deepEqual(
    none.waits.items.map((i) => i.kind === "tool" && [i.toolCallId, i.permission?.requestId, i.permission?.asker]),
    [["t1", "r1", { sessionId: "", name: "Look around" }]],
  );
});

// HRN-023: the panel lists a session's helpers in the order started, each in the
// state its last helper event says, and nothing of them shows in the conversation.
test("helper events fold into the panel's list of helpers", () => {
  const e = (seq: number, type: string, data: object) => ({ v: 1, seq, ts: "2026-12-12T10:00:00Z", sid: "s", type, data });
  const v = buildView([
    e(1, "helper", { sessionId: "h1", name: "Count Go files", state: "working" }),
    e(2, "helper", { sessionId: "h2", name: "Count tests", state: "working" }),
    e(3, "helper", { sessionId: "h1", name: "Count Go files", state: "waiting" }),
    e(4, "helper", { sessionId: "h1", name: "Count Go files", state: "working" }),
    e(5, "helper", { sessionId: "h2", name: "Count tests", state: "done" }),
  ]);
  assert.deepEqual(panelData(v).helpers, [
    { sessionId: "h1", name: "Count Go files", state: "working", told: false },
    { sessionId: "h2", name: "Count tests", state: "done", told: false },
  ]);
  assert.equal(v.items.length, 0);
  assert.deepEqual(panelData(buildView([])).helpers, []);
  // A follow-up: the helper that was done works again.
  const again = buildView([
    e(1, "helper", { sessionId: "h1", name: "A", state: "working" }),
    e(2, "helper", { sessionId: "h1", name: "A", state: "done" }),
    e(3, "helper", { sessionId: "h1", name: "A", state: "working" }),
  ]);
  assert.deepEqual(panelData(again).helpers, [{ sessionId: "h1", name: "A", state: "working", told: false }]);
  // HRN-025: a subagent the agent started by itself says so.
  assert.deepEqual(panelData(buildView([e(1, "helper", { sessionId: "h1", name: "A", state: "working", own: true })])).helpers, [{ sessionId: "h1", name: "A", state: "working", told: false, own: true }]);
  // HRN-023: whether the session has heard of a helper's state, which a new state ends.
  const told = buildView([
    e(1, "helper", { sessionId: "h1", name: "A", state: "working" }),
    e(2, "helper", { sessionId: "h1", name: "A", state: "done" }),
    e(3, "helper", { sessionId: "h1", name: "A", state: "done", told: true }),
  ]);
  assert.deepEqual(panelData(told).helpers, [{ sessionId: "h1", name: "A", state: "done", told: true }]);
  const later = buildView([e(1, "helper", { sessionId: "h1", name: "A", state: "done", told: true }), e(2, "helper", { sessionId: "h1", name: "A", state: "working" })]);
  assert.equal(panelData(later).helpers[0].told, false);
});

// HRN-023: the app's report of a session's helpers is a message of the session's own,
// marked as the app's.
test("the report of a session's helpers is marked as the app's", () => {
  const e = (seq: number, type: string, data: object) => ({ v: 1, seq, ts: "2026-12-13T10:00:00Z", sid: "s", type, data });
  const v = buildView([e(1, "user_message_chunk", { content: { type: "text", text: "FreeLoop reports on helpers you started" }, via: "helpers" })]);
  assert.equal((v.items[0] as any).via, "helpers");
});

// HRN-025: a turn goes on until the agent's subagents are done, so what it says around them is
// several messages, and a subagent may ask while it writes one.
test("each message of the agent is told apart, and a subagent's request cuts none in two", () => {
  const says = (seq: number, messageId: string, text: string, type = "agent_message_chunk") => at(seq, type, { content: { type: "text", text }, ...(messageId ? { messageId } : {}) });
  const asks = (seq: number, requestId: string, subagent: object | null = { sessionId: "sub", name: "Adds a" }) =>
    at(seq, "permission_requested", { requestId, toolCallId: "call_1", title: "touch a", options: [{ optionId: "yes", name: "Allow", kind: "allow_once" }], ...(subagent ? { subagent } : {}) });
  // read folds the events one by one, as they stream in, and all at once: both say the same.
  const read = (...evs: TranscriptEvent[]) => {
    let tr = emptyTranscript;
    for (const ev of evs) viewOf((tr = apply(tr, [ev]).transcript));
    const items = viewOf(tr).items;
    assert.deepEqual(buildView(evs).items, items);
    return items.map((i) => (i.kind === "tool" ? `[${i.title}]` : "text" in i ? `${i.kind} ${i.key}: ${i.text}` : i.kind));
  };

  // The sentence goes on above the request, answered or not, and the next message is below it.
  assert.deepEqual(
    read(
      says(1, "m1", "The notes "),
      asks(2, "perm_1"),
      says(3, "m1", "are still "),
      asks(4, "perm_2"),
      at(5, "permission_decided", { requestId: "perm_1", toolCallId: "call_1", outcome: "allowed", actor: "user", subagent: { sessionId: "sub", name: "Adds a" } }),
      says(6, "m1", "being read."),
      says(7, "m2", "Both "),
      says(8, "m2", "are done."),
    ),
    ["agent 1: The notes are still being read.", "[touch a]", "[touch a]", "agent 7: Both are done."],
  );
  // With nothing between them a blank line is, but where there is one, in what it thinks too.
  assert.deepEqual(read(says(1, "m1", "Still reading."), says(2, "m2", "Both are "), says(3, "m2", "done."), says(4, "m3", "\n\nBye.")), ["agent 1: Still reading.\n\nBoth are done.\n\nBye."]);
  assert.deepEqual(read(says(1, "", "Warning: slow.\n\n"), says(2, "m1", ""), says(3, "m1", "Hello."), says(4, "", "Bye.")), ["agent 1: Warning: slow.\n\nHello.\n\nBye."]);
  assert.deepEqual(read(says(1, "m1", "One.", "agent_thought_chunk"), says(2, "m2", "", "agent_thought_chunk"), says(3, "m2", "Two.", "agent_thought_chunk"), says(4, "m2", "Said.")), ["thought 1: One.\n\nTwo.", "agent 4: Said."]);
  // An agent that gives no IDs is read as before.
  assert.deepEqual(read(says(1, "", "One "), says(2, "", "two."), asks(3, "perm_1"), says(4, "", "three")), ["agent 1: One two.", "[touch a]", "agent 4: three"]);
  // Its own calls and requests stand where they came, also in the middle of a message.
  assert.deepEqual(
    read(says(1, "m1", "Look: "), at(2, "tool_call", { toolCallId: "call_2", title: "ls", status: "completed" }), says(3, "m1", "there."), asks(4, "perm_1", null), says(5, "m1", " So.")),
    ["agent 1: Look: ", "[ls]", "agent 3: there.", "[touch a]", "agent 5:  So."],
  );
  // What a subagent asks before the agent says anything is above it.
  assert.deepEqual(read(asks(1, "perm_1"), says(2, "m1", "Hello.")), ["[touch a]", "agent 2: Hello."]);
  assert.deepEqual(read(says(1, "m1", "Hm.", "agent_thought_chunk"), asks(2, "perm_1"), says(3, "m1", "Hello.")), ["thought 1: Hm.", "[touch a]", "agent 3: Hello."]);
});

test("the Helpers tab lists an agent's own subagents that wait first, then those at work, the last ones first (HRN-025)", () => {
  const h = (sessionId: string, state: string, own?: boolean) => ({ sessionId, name: sessionId, state, told: false, ...(own ? { own } : {}) });
  const list = [h("a", "done", true), h("helper", "waiting"), h("b", "working", true), h("c", "waiting", true), h("d", "stopped", true), h("e", "working", true)];
  assert.deepEqual(ownInOrder(list).map((x) => x.sessionId), ["c", "e", "b", "d", "a"]);
  assert.equal(list[0].sessionId, "a", "the transcript's own list stays as it is");
});

// HRN-022: that the agent is not signed in is an error with a button only while the session is
// in error for it. Once the user signed in, or sent another message, one quiet line is left.
test("an agent that is signed in asks for it no more", () => {
  const items = (events: TranscriptEvent[]) => buildView(events).items.map((i) => (i.kind === "error" ? [i.message, i.signIn] : i.kind === "notice" ? [i.message, i.warn] : i.kind));
  const refused = (seq: number) => [
    at(seq, "turn_started", {}),
    at(seq + 1, "error", { message: "Click Sign in.", signIn: true }),
    at(seq + 2, "turn_ended", { stopReason: "error" }),
    at(seq + 3, "session_status", { status: "error" }),
  ];
  const [asks, asked] = [
    ["Click Sign in.", true],
    ["The agent was not signed in.", false],
  ];
  assert.deepEqual(items(refused(1)), [asks, "turn_end"]);
  assert.deepEqual(items([...refused(1), at(5, "session_status", { status: "idle" }), at(6, "notice", { message: "engine's words", signedIn: "Claude Code" })]), [
    asked,
    "turn_end",
    ["Signed in to Claude Code. Send your message again.", false],
  ]);
  const again = [...refused(1), at(5, "session_status", { status: "running" })];
  assert.deepEqual(items(again), [asked, "turn_end"]);
  // The next message may find it signed out all the same, as may a session that does not start.
  assert.deepEqual(items([...again, ...refused(6)]), [asked, "turn_end", asks, "turn_end"]);
  assert.deepEqual(items([refused(1)[1], refused(1)[3], ...refused(5)]), [asked, asks, "turn_end"]);
  // Any other error stands.
  assert.deepEqual(items([at(1, "error", { message: "No network." }), at(2, "session_status", { status: "running" })]), [["No network.", undefined]]);
});

// ENV-012: a host the sandbox kept a program from can be allowed where the conversation says
// so, until it was, and both are said in the window's language.
test("a host the sandbox refused is offered until it is allowed", () => {
  const refused = (seq: number, host: string) => ev(seq, { message: "engine's words", host });
  const notices = (events: TranscriptEvent[]) => buildView(events).items.map((i) => (i.kind === "notice" ? [i.message, i.host, i.warn] : i.kind));
  const before = [refused(1, "registry.npmjs.org"), refused(2, "pypi.org")];
  assert.deepEqual(
    notices(before).map((n) => n[1]),
    ["registry.npmjs.org", "pypi.org"],
  );
  const after = notices([...before, ev(3, { message: "engine's words", host: "registry.npmjs.org", allowed: true })]);
  assert.deepEqual(
    after.map((n) => [n[1], n[2]]),
    [
      [undefined, true],
      ["pypi.org", true],
      [undefined, false],
    ],
  );
  assert.match(String(after[2][0]), /^registry\.npmjs\.org is allowed now/);
  setLanguage("de");
  assert.match(String(notices(before)[0][0]), /^Die Sandbox hat ein Programm nicht zu registry\.npmjs\.org gelassen/);
  setLanguage("en");
  // One that leads to this computer's network is only told of, as the engine says it.
  assert.deepEqual(notices([ev(1, { message: "It leads to an address here." })]), [["It leads to an address here.", undefined, true]]);
});
