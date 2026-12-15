// What a session's Settings tab lists (GUI-055, issue 093): the rows of its Runs on and
// Folders groups, beside the controls the engine offers for the session's harness, the
// same for every harness (HRN-001). Pure, so sessionSettings.test.ts covers it;
// SessionSettings.tsx draws it.
import type { Rule, Session, SessionOption } from "./api.ts";
import { t, type PlainKey } from "./i18n.ts";

export interface SettingRow {
  label: PlainKey;
  value: string;
  // A path or an ID, shown as code.
  code?: boolean;
}

// The names the window knows for what the session runs on; "" for an optimizer or a
// workflow that is off.
export interface SourceNames {
  harness: string;
  profile: string;
  provider: string;
  optimizer: string;
  workflow: string;
}

// runsOnRows are what the session runs on. The model and the effort are rows only
// where the engine offers no control for them, as for an agent that has not said
// what it offers yet; the provider only for the built-in agent, which uses one.
export function runsOnRows(s: Session, names: SourceNames, options: readonly SessionOption[]): SettingRow[] {
  const has = (category: string) => options.some((o) => o.category === category);
  const rows: SettingRow[] = [
    { label: "panel.info.harness", value: names.harness },
    { label: "settings.defaults.profile", value: names.profile },
  ];
  if (s.providerId) rows.push({ label: "settings.defaults.provider", value: names.provider });
  if (!has("model")) rows.push({ label: "settings.defaults.model", value: s.model, code: true });
  if (!has("thought_level") && s.harnessId === "builtin") rows.push({ label: "profiles.effort", value: s.effort || t("panel.settings.effortProfile") });
  rows.push({ label: "composer.workflow", value: names.workflow || t("panel.settings.off") });
  rows.push({ label: "composer.optimizer", value: names.optimizer || t("panel.settings.off") });
  return rows;
}

// folderRows are the folder the session works in, and for a worktree the project it
// belongs to and its branch.
export function folderRows(s: Session): SettingRow[] {
  if (!s.worktree) return [{ label: "panel.settings.folder", value: s.projectRoot, code: true }];
  const rows: SettingRow[] = [
    { label: "panel.settings.folder", value: s.worktree, code: true },
    { label: "panel.info.project", value: s.projectRoot, code: true },
  ];
  if (s.worktreeBranch) rows.push({ label: "panel.settings.worktreeBranch", value: s.worktreeBranch, code: true });
  return rows;
}

// foldersNote says what follows the session's own folder (ENV-011): git, the Diff tab,
// checkpoints and @ mentions, and, once folders are added, that they leave those out.
export function foldersNote(s: Session): "panel.settings.oneFolder" | "panel.settings.ownFolderOnly" {
  return (s.folders ?? []).length > 0 ? "panel.settings.ownFolderOnly" : "panel.settings.oneFolder";
}

// rememberedElsewhere are the folders remembered for the session's project that the
// session does not have (issue 097), listed apart so they can be forgotten here too.
export function rememberedElsewhere(folders: readonly string[], remembered: readonly string[]): string[] {
  return remembered.filter((r) => !folders.includes(r));
}

// isProtectRule says a rule is a protected path the user added (SEC-022): a deny rule
// with every tool on a path, as Protect a path makes one. The Settings tab lists these
// under Protected paths, and the rest under the session's rules.
export function isProtectRule(r: Rule): boolean {
  return r.effect === "deny" && r.tool === "*" && !!r.path && !r.command;
}

// userProtected are the paths the user protected from the app, the session's first:
// those it can take away again here. Those of an environment, a profile or a project
// are in their files.
export function userProtected(rules: readonly Rule[]): Rule[] {
  const rank = (r: Rule) => (r.scope === "session" ? 0 : 1);
  return rules.filter((r) => isProtectRule(r) && (r.scope === "session" || r.scope === "global")).sort((a, b) => rank(a) - rank(b));
}
