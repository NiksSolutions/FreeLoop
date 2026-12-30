// An AFK run in words (WFL-005, WFL-006): what the policy says of a command it will
// want, which to offer allowed, and how far a run has got. Pure, so afk.test.ts
// covers it.
import { formatCost } from "./cost.ts";
import { t, type PlainKey } from "./i18n.ts";

export interface CommandLike {
  command: string;
  from: string;
  outcome: string;
}

export interface StepLike {
  issue: string;
  title: string;
  state: string;
  // Why its session has not started yet, or has not gone on, such as an agent's limit.
  waiting?: string;
  sessionId?: string;
  // When the run began on the issue.
  startedAt?: string;
  // Its review's session, and what the run says of it (why it stopped there).
  reviewId?: string;
  // Its merge session, in a run of several issues at once, when its branch could not
  // be fast-forwarded into the run's branch (WFL-007).
  mergeId?: string;
  // How its branch reached the run's branch: "fast-forward", by the app itself, or
  // "session", by its merge session.
  merge?: string;
  note?: string;
  // When the run finished with the issue (its review ended).
  endedAt?: string;
  // What the user wrote when they sent it back after QA (WFL-016).
  sentBack?: string;
}

// An open AFK issue the start dialog offers, as the plan lists it.
export interface PlanIssueLike {
  id: string;
  title: string;
  ready: boolean;
  waitsOn: string[] | null;
}

// chosenIssues says what a run of the ticked issues would do (WFL-005): the first it takes
// up, and for each ticked issue what it waits on that this run does not do, so that it
// would be left. With no first, nothing would start.
export function chosenIssues<T extends PlanIssueLike>(issues: T[], ticked: string[]): { first?: T; left: Record<string, string[]> } {
  const chosen = issues.filter((i) => ticked.includes(i.id));
  // What the run can come to: what is ready, then what waits only on that, and so on.
  const reach = new Set<string>();
  for (let grew = true; grew; ) {
    grew = false;
    for (const i of chosen) {
      if (reach.has(i.id) || !(i.ready || (i.waitsOn ?? []).every((w) => reach.has(w)))) continue;
      reach.add(i.id);
      grew = true;
    }
  }
  const left: Record<string, string[]> = {};
  for (const i of chosen) if (!reach.has(i.id)) left[i.id] = (i.waitsOn ?? []).filter((w) => !reach.has(w));
  return { first: chosen.find((i) => i.ready), left };
}

export interface RunLike {
  state: string;
  reason?: string;
  // Why a run of several issues at once is winding down: it starts nothing new, and
  // stops with this once what is in flight has finished and merged (WFL-007).
  winding?: string;
  steps: StepLike[] | null;
  branch?: string;
  // The model its issues run on, named for a person, and their effort (WFL-014).
  modelLabel?: string;
  effort?: string;
}

// planProblem is why a run cannot start, as the start dialog says it: in the window's
// language the last run's branch not merged yet (OQ-040) and the project's check waiting
// for approval (HRN-024), else the engine's text.
export function planProblem(plan: { problem: string; unmerged?: string; checkWaits?: boolean }): string {
  if (plan.checkWaits) return t("afk.dialog.checkWaits", { file: ".freeloop/check.yaml" });
  return plan.unmerged ? t("afk.dialog.unmerged", { branch: plan.unmerged }) : plan.problem;
}

// outsideNotes says which of the profiles ids have an agent the run would start outside the
// sandbox, and why, each once (ENV-012).
export function outsideNotes(plan: { outside?: Record<string, string | undefined> | null }, profiles: { id: string; harness: string }[], ids: string[]): string[] {
  const why = ids.map((id) => plan.outside?.[profiles.find((p) => p.id === id)?.harness || "builtin"] ?? "");
  return [...new Set(why)].filter(Boolean);
}

// checkRounds says what the project's check means for a run's issues: done once it
// passes, and how often a failure goes back to the issue's session.
export function checkRounds(info: { effective: { rounds: number | null }; defaultRounds: number }): string {
  const count = info.effective.rounds ?? info.defaultRounds;
  return count === 0 ? t("afk.dialog.checkNoRounds") : t("afk.dialog.checkRounds", { count });
}

// atOnceOf reads the start dialog's "Issues at once" (WFL-007): a whole number from 1
// to the queue's limit, or undefined when what was typed is not one.
export function atOnceOf(typed: string, max: number): number | undefined {
  if (!/^\d+$/.test(typed.trim())) return undefined;
  const n = Number(typed.trim());
  return n >= 1 && n <= max ? n : undefined;
}

// commandOutcome says what a session of the run would meet now.
export function commandOutcome(c: CommandLike): string {
  switch (c.outcome) {
    case "allowed":
      return t("afk.outcome.allowed");
    case "denied":
      return t("afk.outcome.denied");
    case "ask":
      return t("afk.outcome.ask");
    default:
      return t("afk.outcome.unknown");
  }
}

// defaultAllow ticks what would ask and is not denied: the run's own commands and
// the project's checks, which an unattended session otherwise waits on. The
// project's other check targets are offered unticked: what they touch is not known.
export function defaultAllow(cmds: CommandLike[]): string[] {
  return cmds.filter((c) => c.outcome === "ask" && c.from !== "project-more").map((c) => c.command);
}

// commandsFor are the commands the start dialog offers for a run of so many issues at
// once: what a merge session wants is offered only when there will be merges (WFL-007).
export function commandsFor<T extends CommandLike>(cmds: T[], atOnce: number): T[] {
  return atOnce > 1 ? cmds : cmds.filter((c) => c.from !== "merge");
}

// commandFrom says where an offered command comes from.
export function commandFrom(from: string): string {
  switch (from) {
    case "merge":
      return t("afk.from.merge");
    case "project":
      return t("afk.from.project");
    case "project-more":
      return t("afk.from.projectMore");
    default:
      return t("afk.from.workflow");
  }
}

const STEP: Record<string, PlainKey> = {
  working: "afk.step.working",
  reviewing: "afk.step.reviewing",
  to_merge: "afk.step.toMerge",
  merging: "afk.step.merging",
  qa: "afk.step.qa",
  qa_done: "afk.step.qaDone",
  failed: "afk.step.failed",
  sent_back: "afk.step.sentBack",
  reopened: "afk.step.reopened",
};

// stepWaits reports a step whose session waits: to start, or to go on once a limit of its
// agent's account resets.
export function stepWaits(s: StepLike): boolean {
  return !!s.waiting && (s.state === "working" || s.state === "reviewing" || s.state === "merging");
}

// began reports that the session of a step's state has started; a review's always has.
const began = (s: StepLike) => s.state === "reviewing" || !!(s.state === "merging" ? s.mergeId : s.sessionId);

export function stepLabel(s: StepLike): string {
  if (stepWaits(s)) return t(began(s) ? "afk.step.waitingToGoOn" : "afk.step.waiting", { reason: s.waiting! });
  return STEP[s.state] ? t(STEP[s.state]) : s.state;
}

// mergedHow says how an issue reached the run's branch, in a run of several issues at
// once; nothing for an issue that has not, and in a run of one issue at a time.
export function mergedHow(s: StepLike): string {
  if (s.merge === "fast-forward") return t("afk.run.forwarded");
  if (s.merge === "session") return t("afk.run.mergedBySession");
  return "";
}

// waitingStep is the run's issue whose session waits, if any.
export function waitingStep(r: RunLike): StepLike | undefined {
  if (r.state !== "running" && r.state !== "paused") return undefined;
  return (r.steps ?? []).find(stepWaits);
}

// The run's line by its state; a state the app does not know reads as stopped.
const LINE = {
  running: "afk.line.running",
  paused: "afk.line.paused",
  finished: "afk.line.finished",
  stopped: "afk.line.stopped",
} as const;

// runLine sums a run up in one line.
export function runLine(r: RunLike): string {
  // An issue done again counts once, by its last step.
  const steps = (r.steps ?? []).filter((s) => s.state !== "reopened");
  const done = steps.filter((s) => s.state === "qa" || s.state === "qa_done").length;
  const now = steps.find((s) => s.state === "working" || s.state === "reviewing" || s.state === "to_merge" || s.state === "merging");
  const line = r.state === "running" || r.state === "paused" || r.state === "finished" ? LINE[r.state] : LINE.stopped;
  const parts = [t(line, { done, count: steps.length })];
  if (now) parts.push(`${now.issue} ${stepLabel(now)}`);
  if (r.winding && (r.state === "running" || r.state === "paused")) parts.push(t("afk.line.winding", { reason: r.winding }));
  if (r.reason && r.state !== "running") parts.push(r.reason);
  if (r.modelLabel) parts.push(t("afk.line.issuesOn", { model: [r.modelLabel, r.effort].filter(Boolean).join(" · ") }));
  return parts.join(" · ");
}

// A run's cost and an issue's (WFL-015), as the engine's RunCost gives them.
export interface CostPartLike {
  cost: number;
  unpriced: boolean;
  models: { model: string }[] | null;
}

// costAmount is a part's priced sum, saying when some of it has no price.
export function costAmount(p: CostPartLike): string {
  if (p.unpriced && p.cost === 0) return t("afk.cost.unpricedOnly");
  return p.unpriced ? `${formatCost(p.cost)} ${t("afk.cost.unpriced")}` : formatCost(p.cost);
}

// The models a part ran on; an agent that named none adds no name.
const models = (p: CostPartLike) => [...new Set((p.models ?? []).map((m) => m.model).filter(Boolean))].join(", ");

// runCostLine sums a run's cost up: each part with its models, then the total;
// nothing before anything was used. The merges are part of the issues' work, said
// after it, and not counted again in the total (WFL-007).
export function runCostLine(rc: { planning: CostPartLike; issues: CostPartLike; merges?: CostPartLike | null; reviews: CostPartLike; total: number; unpriced: boolean }): string {
  const parts: string[] = [];
  const none: CostPartLike = { cost: 0, unpriced: false, models: null };
  for (const [key, p] of [["afk.cost.planning", rc.planning], ["afk.cost.issues", rc.issues], ["afk.cost.merges", rc.merges ?? none], ["afk.cost.reviews", rc.reviews]] as const) {
    if (!(p.models ?? []).length) continue;
    parts.push(models(p) ? t("afk.cost.part", { part: t(key), cost: costAmount(p), models: models(p) }) : t("afk.cost.partNoModel", { part: t(key), cost: costAmount(p) }));
  }
  if (!parts.length) return "";
  parts.push(t("afk.cost.total", { cost: costAmount({ cost: rc.total, unpriced: rc.unpriced, models: null }) }));
  return parts.join(" · ");
}

// issueCostLine is an issue's session and review together, and its commit.
export function issueCostLine(ic: CostPartLike & { commit: string }): string {
  const parts = [!(ic.models ?? []).length ? t("afk.cost.none") : models(ic) ? t("afk.cost.issue", { cost: costAmount(ic), models: models(ic) }) : t("afk.cost.issueNoModel", { cost: costAmount(ic) })];
  if (ic.commit) parts.push(t("afk.cost.commit", { commit: ic.commit.slice(0, 7) }));
  return parts.join(" · ");
}
