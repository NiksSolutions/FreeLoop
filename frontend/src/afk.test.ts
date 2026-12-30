import assert from "node:assert/strict";
import { test } from "node:test";
import { atOnceOf, checkRounds, chosenIssues, commandFrom, commandsFor, mergedHow, commandOutcome, costAmount, defaultAllow, issueCostLine, outsideNotes, planProblem, runCostLine, runLine, stepLabel, stepWaits, waitingStep } from "./afk.ts";
import { setLanguage } from "./i18n.ts";

test("a run offers to allow what would ask, never what is denied", () => {
  const cmds = [
    { command: "git commit *", from: "workflow", outcome: "ask" },
    { command: "git push *", from: "workflow", outcome: "denied" },
    { command: "go test *", from: "project", outcome: "allowed" },
    { command: "make test", from: "project", outcome: "ask" },
  ];
  assert.deepEqual(defaultAllow(cmds), ["git commit *", "make test"]);
  assert.equal(commandOutcome(cmds[1]), "denied by your policy");
  assert.equal(commandOutcome(cmds[2]), "already allowed");
});

test("a run sums itself up in a line", () => {
  const steps = [
    { issue: "001-store", title: "Store", state: "qa" },
    { issue: "002-search", title: "Search", state: "reviewing" },
  ];
  assert.equal(runLine({ state: "running", steps }), "AFK run going on: 1 of 2 issues done · 002-search in review");
  assert.equal(runLine({ state: "finished", steps: [steps[0]], reason: "Every AFK issue is done." }), "AFK run finished: 1 of 1 issue done · Every AFK issue is done.");
  // WFL-014: where its issues went.
  assert.equal(runLine({ state: "finished", steps: [steps[0]], modelLabel: "small (Demo small)", effort: "low" }), "AFK run finished: 1 of 1 issue done · Issues on small (Demo small) · low");
  assert.equal(stepLabel({ issue: "x", title: "x", state: "qa_done" }), "QA'd");
});

test("a run says why its issue has not started", () => {
  const waiting = "Claude Code's weekly limit is at 96 % until Tue 06:00";
  const run = { state: "running", steps: [{ issue: "001-store", title: "Store", state: "working", waiting }] };
  assert.equal(runLine(run), `AFK run going on: 0 of 1 issue done · 001-store waiting to start: ${waiting}`);
  assert.equal(waitingStep(run)?.issue, "001-store");
  // A session that began and stopped at a limit waits to go on, as a review or a merge does.
  for (const step of [{ state: "working", sessionId: "ses_1" }, { state: "reviewing", sessionId: "ses_1", reviewId: "ses_2" }, { state: "merging", mergeId: "ses_3" }]) {
    const going = { ...run, steps: [{ ...run.steps[0], ...step }] };
    assert.equal(runLine(going), `AFK run going on: 0 of 1 issue done · 001-store waiting to go on: ${waiting}`);
    assert.equal(waitingStep(going)?.issue, "001-store");
  }
  assert.equal(stepWaits({ issue: "x", title: "x", state: "failed", waiting }), false);
  // Once it has started, or the run has ended, nothing waits.
  assert.equal(waitingStep({ ...run, steps: [{ ...run.steps[0], waiting: "" }] }), undefined);
  assert.equal(waitingStep({ ...run, state: "stopped" }), undefined);
});

test("the project's other check targets are offered unticked (WFL-009)", () => {
  const cmds = [
    { command: "make test", from: "project", outcome: "ask" },
    { command: "make check-app", from: "project-more", outcome: "ask" },
  ];
  assert.deepEqual(defaultAllow(cmds), ["make test"]);
  assert.equal(commandFrom("project-more"), "another of the project's checks");
});

// WFL-015: what a run and an issue cost, by part and model, unpriced usage said.
test("a run's cost in one line, and an issue's", () => {
  const part = (cost: number, unpriced: boolean, ...models: string[]) => ({ cost, unpriced, models: models.map((model) => ({ providerId: "p", model, cost, priced: !unpriced })) });
  assert.equal(costAmount(part(1.2, false)), "$1.20");
  assert.equal(costAmount(part(0.5, true)), "$0.50 + unpriced");
  assert.equal(costAmount(part(0, true)), "unpriced");
  const rc = { planning: part(1.2, false, "opus"), issues: part(0.08, false, "qwen"), reviews: part(0, true, "b"), total: 1.28, unpriced: true };
  assert.equal(runCostLine(rc), "Planning $1.20 on opus · Issues $0.08 on qwen · Reviews unpriced on b · total $1.28 + unpriced");
  assert.equal(runCostLine({ ...rc, planning: part(0, false) }), "Issues $0.08 on qwen · Reviews unpriced on b · total $1.28 + unpriced");
  assert.equal(runCostLine({ planning: part(0, false), issues: part(0, false), reviews: part(0, false), total: 0, unpriced: false }), "");
  assert.equal(issueCostLine({ ...part(0.3, false, "qwen", "b"), commit: "0123456789abcdef" }), "Cost $0.30 on qwen, b · commit 0123456");
  // An agent that names no model adds no empty name.
  assert.equal(runCostLine({ ...rc, planning: part(0, false), issues: part(6.22, true, "", "sonnet") }), "Issues $6.22 + unpriced on sonnet · Reviews unpriced on b · total $1.28 + unpriced");
  assert.equal(runCostLine({ ...rc, planning: part(0, false), reviews: part(0, false), issues: part(1, false, "") }), "Issues $1.00 · total $1.28 + unpriced");
});

// OQ-040: the last run's branch, not merged yet, keeps a new run from starting, and the
// dialog says so in the window's language, naming the branch; any other problem is the
// engine's, as given.
test("a run's branch not merged yet is said in each language", () => {
  const plan = { problem: "Merge freeloop/afk-1-abc first …", unmerged: "freeloop/afk-1-abc" };
  const said: string[] = [];
  for (const lang of ["en", "de", "nl"] as const) {
    setLanguage(lang);
    said.push(planProblem(plan));
  }
  setLanguage("en");
  for (const text of said) assert.ok(text.includes("freeloop/afk-1-abc"), text);
  assert.equal(new Set(said).size, 3);
  assert.match(said[0], /^Merge freeloop\/afk-1-abc first/);
  assert.equal(planProblem({ problem: "No AFK issue is ready: each is done, blocked, or for a person.", unmerged: "" }), "No AFK issue is ready: each is done, blocked, or for a person.");
});

// ENV-012: only the agents chosen for the run are said to run outside the sandbox.
test("the start dialog says which chosen agents run outside the sandbox", () => {
  const plan = { outside: { "claude-code": "Claude Code runs its commands outside the sandbox.", builtin: "The built-in agent does." } };
  const profiles = [{ id: "cc", harness: "claude-code" }, { id: "cc2", harness: "claude-code" }, { id: "default", harness: "" }, { id: "codex", harness: "codex" }];
  assert.deepEqual(outsideNotes(plan, profiles, ["cc", "cc2"]), [plan.outside["claude-code"]]);
  assert.deepEqual(outsideNotes(plan, profiles, ["cc", "default"]), [plan.outside["claude-code"], plan.outside.builtin]);
  assert.deepEqual(outsideNotes(plan, profiles, ["codex"]), []);
  assert.deepEqual(outsideNotes({ outside: null }, profiles, ["cc"]), []);
});

// HRN-024: the start dialog says in each language that the project's own check waits for
// approval, and what a check means for the issues: the project's rounds, else the usual.
test("the start dialog says what the project's check does", () => {
  const plan = { problem: "The check in /p/.freeloop/check.yaml waits for your approval in Settings, Permissions.", checkWaits: true };
  const said: string[] = [];
  for (const lang of ["en", "de", "nl"] as const) {
    setLanguage(lang);
    said.push(planProblem(plan));
    assert.match(checkRounds({ effective: { rounds: null }, defaultRounds: 3 }), /3/);
  }
  setLanguage("en");
  assert.equal(new Set(said).size, 3);
  for (const text of said) assert.ok(text.includes(".freeloop/check.yaml"), text);
  assert.match(checkRounds({ effective: { rounds: 1 }, defaultRounds: 3 }), /back to its session once/);
  assert.match(checkRounds({ effective: { rounds: 0 }, defaultRounds: 3 }), /not sent back/);
});

// WFL-007: the start dialog's "Issues at once" is a whole number from 1 to the queue's limit.
test("issues at once is a whole number from 1 to the queue's limit", () => {
  assert.equal(atOnceOf("1", 3), 1);
  assert.equal(atOnceOf(" 3 ", 3), 3);
  for (const typed of ["", "0", "4", "-1", "1.5", "two", "2e0"]) assert.equal(atOnceOf(typed, 3), undefined, typed);
});

// WFL-007: a run of several issues at once may have several in progress, and one
// reviewed and waiting to reach the run's branch.
test("a reviewed issue of a run of several at once waits to merge", () => {
  assert.equal(stepLabel({ issue: "x", title: "x", state: "to_merge" }), "waiting to merge");
  const steps = [
    { issue: "001-store", title: "Store", state: "to_merge" },
    { issue: "002-search", title: "Search", state: "working" },
  ];
  assert.equal(runLine({ state: "running", steps }), "AFK run going on: 0 of 2 issues done · 001-store waiting to merge");
});

// WFL-007: what a merge session wants is offered only for a run that will merge, and a
// merge that waits for room or is going on says so.
test("git merge is offered only for several issues at once", () => {
  const cmds = [
    { command: "git commit *", from: "workflow", outcome: "ask" },
    { command: "git merge *", from: "merge", outcome: "ask" },
  ];
  assert.deepEqual(commandsFor(cmds, 1).map((c) => c.command), ["git commit *"]);
  assert.deepEqual(commandsFor(cmds, 2).map((c) => c.command), ["git commit *", "git merge *"]);
  assert.deepEqual(defaultAllow(commandsFor(cmds, 2)), ["git commit *", "git merge *"]);
  assert.equal(commandFrom("merge"), "for merging the issues' branches");
  assert.equal(stepLabel({ issue: "x", title: "x", state: "merging" }), "merging into the run");
  assert.equal(stepLabel({ issue: "x", title: "x", state: "merging", waiting: "starting sessions is paused in Settings → Workflows" }), "waiting to start: starting sessions is paused in Settings → Workflows");
  const run = { state: "running", steps: [{ issue: "001-store", title: "Store", state: "merging", waiting: "starting sessions is paused in Settings → Workflows" }] };
  assert.equal(waitingStep(run)?.issue, "001-store");
});

// WFL-007: a run of several issues at once that met a failure says it is winding
// down and why, while what is in flight goes on; once stopped, its reason says it.
test("a run winding down says so, and why", () => {
  const winding = "001-store's session ended without marking it done; see the session for more.";
  const steps = [
    { issue: "001-store", title: "Store", state: "failed" },
    { issue: "002-search", title: "Search", state: "reviewing" },
  ];
  assert.equal(runLine({ state: "running", winding, steps }), `AFK run going on: 0 of 2 issues done · 002-search in review · Winding down, nothing new starts: ${winding}`);
  const stopped = runLine({ state: "stopped", winding, reason: winding, steps: [steps[0]] });
  assert.ok(stopped.endsWith(winding) && !stopped.includes("Winding down"), stopped);
});

// WFL-007, WFL-015: the merges are part of the issues' work: said after it, with their
// model, and not counted again in the total; a run of one issue at a time has none.
test("a run's cost says how much of the issues' work was merging", () => {
  const part = (cost: number, model: string) => ({ cost, unpriced: false, models: [{ model }] });
  const none = { cost: 0, unpriced: false, models: [] };
  const rc = { planning: none, issues: part(3, "small"), merges: part(1, "small"), reviews: part(2, "big"), total: 5, unpriced: false };
  assert.equal(runCostLine(rc), "Issues $3.00 on small · of which merging $1.00 on small · Reviews $2.00 on big · total $5.00");
  assert.equal(runCostLine({ ...rc, merges: none }), "Issues $3.00 on small · Reviews $2.00 on big · total $5.00");
  // A run recorded by a build before merges were told apart.
  assert.equal(runCostLine({ planning: none, issues: part(3, "small"), reviews: none, total: 3, unpriced: false }), "Issues $3.00 on small · total $3.00");
});

// WFL-007: the run view says how each issue reached the run's branch.
test("an issue says how it reached the run's branch", () => {
  const step = { issue: "001-a", title: "A", state: "qa" };
  assert.equal(mergedHow({ ...step, merge: "fast-forward" }), "Moved the run's branch forward: no merge was needed.");
  assert.equal(mergedHow({ ...step, merge: "session", mergeId: "m1" }), "Merged into the run's branch by a merge session.");
  assert.equal(mergedHow(step), "");
  assert.equal(mergedHow({ ...step, state: "merging", mergeId: "m1" }), "");
});

// WFL-005: with issues unticked, the start dialog says which the run takes up first and
// which it would leave, since they wait on something it does not do.
test("the issues chosen for a run: the first, and what would be left", () => {
  const issues = [
    { id: "001-a", title: "A", ready: true, waitsOn: [] },
    { id: "002-b", title: "B", ready: false, waitsOn: ["001-a"] },
    { id: "003-c", title: "C", ready: false, waitsOn: ["002-b"] },
    { id: "004-d", title: "D", ready: false, waitsOn: ["001-a", "009-human"] },
  ];
  assert.deepEqual(chosenIssues(issues, ["003-c", "001-a", "002-b"]), { first: issues[0], left: {} });
  assert.deepEqual(chosenIssues(issues, ["001-a", "003-c", "004-d"]), { first: issues[0], left: { "003-c": ["002-b"], "004-d": ["009-human"] } });
  assert.deepEqual(chosenIssues(issues, ["002-b", "003-c"]), { first: undefined, left: { "002-b": ["001-a"], "003-c": ["002-b"] } });
  assert.deepEqual(chosenIssues(issues, []), { first: undefined, left: {} });
});

// WFL-016: an issue done again counts once in the run's line, by its last step.
test("an issue sent back counts once", () => {
  const steps = [
    { issue: "001-a", title: "", state: "reopened" },
    { issue: "002-b", title: "", state: "qa_done" },
    { issue: "001-a", title: "", state: "working" },
  ];
  assert.match(runLine({ state: "running", steps }), /^AFK run going on: 1 of 2 issues done · 001-a working/);
  assert.equal(stepLabel({ issue: "001-a", title: "", state: "sent_back" }), "sent back, to be done again");
});
