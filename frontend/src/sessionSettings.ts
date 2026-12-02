// What a session's Settings tab lists (GUI-055, issue 093): the rows of its Runs on and
// Folders groups, beside the controls the engine offers for the session's harness, the
// same for every harness (HRN-001). Pure, so sessionSettings.test.ts covers it;
// SessionSettings.tsx draws it.
import type { Session, SessionOption } from "./api.ts";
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
