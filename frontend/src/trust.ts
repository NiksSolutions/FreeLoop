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
type AgentFile = { path: string; hooks?: string[] | null; allows?: boolean };
type Worktree = { copy?: string[] | null; setup?: string; run?: string; archive?: string };

// trustLines says what trusting a project lets run or try (SEC-006, SEC-015): its
// .freeloop/ hooks, the hooks an agent such as Claude Code or Copilot CLI would run
// from the repository's own settings, agent settings that tell the agent not to ask,
// which the app's policy still overrules, and its worktree scripts (SES-016). Every
// trust button shows these, and the engine trusts only what was shown (trustDigest).
export function trustLines(s: { hooks?: HookLine[] | null; agentConfig?: AgentFile[] | null; worktree?: Worktree | null }): string[] {
  const out = (s.hooks ?? []).map((h) =>
    h.match ? t("trust.hookMatching", { event: h.event, match: h.match, command: h.command }) : t("trust.hook", { event: h.event, command: h.command }),
  );
  for (const f of s.agentConfig ?? []) {
    if ((f.hooks ?? []).length > 0) out.push(t("trust.agentHooks", { path: f.path, hooks: (f.hooks ?? []).join(", ") }));
    if (f.allows) out.push(t("trust.agentAllows", { path: f.path }));
  }
  const w = s.worktree;
  if ((w?.copy ?? []).length > 0) out.push(t("trust.worktreeCopy", { files: (w?.copy ?? []).join(", ") }));
  for (const step of ["setup", "run", "archive"] as const) if (w?.[step]) out.push(t("trust.worktreeScript", { step, command: w[step] }));
  return out;
}

