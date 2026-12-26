import { visibleCommand } from "./a11y.ts";
import { t } from "./i18n.ts";

// What the "Trust project" actions do next. The hooks a project would run are
// shown before it is trusted (EXT-005), so not knowing them is not the same as
// there being none: null means the lookup has not answered or failed.
export type TrustStep = "lookup" | "confirm" | "trust";

export function trustStep(hooks: readonly unknown[] | null, ask: boolean): TrustStep {
  if (hooks === null) return "lookup";
  return ask && hooks.length > 0 ? "confirm" : "trust";
}

type HookLine = { event: string; match?: string; command: string };
type AgentFile = { path: string; hooks?: string[] | null; allows?: boolean; runs?: boolean };
type Worktree = { copy?: string[] | null; setup?: string; run?: string; archive?: string };
type Check = { command?: string; rounds?: number | null; minutes?: number };

// trustLines says what trusting a project lets run or try (SEC-006, SEC-015): its
// .freeloop/ hooks, the hooks an agent such as Claude Code or Copilot CLI would run from
// the repository's own settings, what else an agent acts on by itself, such as a plugin's
// folder, agent settings that tell the agent not to ask, which the app's policy still
// overrules, its worktree scripts (SES-016), and its check with the rounds and the time it
// asks for (HRN-024). Every trust button shows these, and the engine trusts only what was
// shown (trustDigest). The project's files wrote every value in them, so a line break or a
// character that hides or reorders text shows as what it is, as in an approval
// (visibleCommand).
export function trustLines(s: { hooks?: HookLine[] | null; agentConfig?: AgentFile[] | null; worktree?: Worktree | null; check?: Check | null }): string[] {
  const v = visibleCommand;
  const out = (s.hooks ?? []).map((h) =>
    h.match ? t("trust.hookMatching", { event: v(h.event), match: v(h.match), command: v(h.command) }) : t("trust.hook", { event: v(h.event), command: v(h.command) }),
  );
  for (const f of s.agentConfig ?? []) {
    if ((f.hooks ?? []).length > 0) out.push(t("trust.agentHooks", { path: v(f.path), hooks: v((f.hooks ?? []).join(", ")) }));
    if (f.runs) out.push(t("trust.agentRuns", { path: v(f.path) }));
    else if (f.allows) out.push(t("trust.agentAllows", { path: v(f.path) }));
  }
  const w = s.worktree;
  if ((w?.copy ?? []).length > 0) out.push(t("trust.worktreeCopy", { files: v((w?.copy ?? []).join(", ")) }));
  for (const step of ["setup", "run", "archive"] as const) if (w?.[step]) out.push(t("trust.worktreeScript", { step, command: v(w[step]) }));
  const c = s.check;
  if (c?.command) out.push(t("trust.check", { command: v(c.command) }));
  if (typeof c?.rounds === "number") out.push(t("trust.checkRounds", { rounds: c.rounds }));
  if (c?.minutes) out.push(t("trust.checkMinutes", { minutes: c.minutes }));
  return out;
}

