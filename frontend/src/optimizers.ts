// How new sessions inherit a token optimizer (HRN-019), for what the forms say;
// the engine decides the same way.
import { t } from "./i18n.ts";

export const OPTIMIZER_OFF = "off";

// inheritedOptimizer is what a new session gets when nothing is chosen for it:
// the profile's optimizer, then the default in Settings.
export function inheritedOptimizer(profileOptimizer: string | undefined, settingsDefault: string | undefined): string {
  const id = profileOptimizer || settingsDefault || "";
  return id === OPTIMIZER_OFF ? "" : id;
}

// inheritedLabel is the form's first choice, saying where the value comes from.
export function inheritedLabel(profileOptimizer: string | undefined, settingsDefault: string | undefined, list: { id: string; name: string }[]): string {
  const id = inheritedOptimizer(profileOptimizer, settingsDefault);
  const name = id ? (list.find((o) => o.id === id)?.name ?? id) : t("optimizers.off");
  return t(profileOptimizer ? "optimizers.fromProfile" : "optimizers.fromSettings", { name });
}

// chosenOrInherited is what a new session gets for a choice the form may leave to its
// profile and Settings, an optimizer (HRN-019) or a workflow (WFL-002): the form's own
// choice, else what it inherits; off is none.
export function chosenOrInherited(chosen: string, profileValue: string | undefined, settingsDefault: string | undefined): string {
  if (chosen) return chosen === OPTIMIZER_OFF ? "" : chosen;
  return inheritedOptimizer(profileValue, settingsDefault);
}

// foldedChoice names what a session gets, on the new-session form's folded line of more
// options (HRN-004), in the composer's words: "Optimizer: RTK", or "Optimizer off".
export function foldedChoice(kind: "optimizer" | "workflow", id: string, list: { id: string; name: string }[]): string {
  if (!id) return t(kind === "optimizer" ? "composer.optimizer.off" : "composer.workflow.off");
  return `${t(kind === "optimizer" ? "composer.optimizer" : "composer.workflow")}: ${list.find((o) => o.id === id)?.name ?? id}`;
}
