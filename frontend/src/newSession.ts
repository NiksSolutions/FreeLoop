// What the new-session form starts with (HRN-004, SET-004). Pure, so
// newSession.test.ts covers it.

type Defaults = { providerId: string; model: string; environmentId: string; profileId: string };
type ProjectDefaults = { defaultEnvironmentId: string; defaultProfileId: string };

// startingModel is the provider and model the form starts on: the configured defaults,
// else the first of the user's own providers, else the first. The default model goes
// with its own provider, or with the first when Settings leaves the provider at the
// first in the list; a default provider since removed takes its model with it.
export function startingModel(providers: { id: string; builtin: boolean; defaultModel: string }[], defaults?: Defaults): { providerId: string; model: string } {
  const initial = providers.find((p) => p.id === defaults?.providerId) ?? providers.find((p) => !p.builtin) ?? providers[0];
  const withIt = !!initial && (initial.id === defaults?.providerId || !defaults?.providerId);
  return { providerId: initial?.id ?? "", model: (withIt && defaults?.model) || initial?.defaultModel || "" };
}

// startingProfile is the profile the form preselects: the chosen project's default, else
// the configured default, else fallback.
export function startingProfile(defaults: Defaults | undefined, fallback: string, project?: ProjectDefaults): string {
  return project?.defaultProfileId || defaults?.profileId || fallback;
}

// startingEnvironment is the environment the form preselects: the chosen project's
// default, else the configured default, else the local one. Before a project is chosen,
// empty leaves it to the engine.
export function startingEnvironment(defaults: Defaults | undefined, project?: ProjectDefaults): string {
  if (!project) return defaults?.environmentId ?? "";
  return project.defaultEnvironmentId || defaults?.environmentId || "local";
}

// profileGroups lists the form's profiles grouped by harness, in the harnesses' order,
// each harness's own profiles before those of the project's .freeloop/. A profile that
// names no harness runs on the built-in one; a group with no profile is left out.
export function profileGroups<H extends { id: string }, P extends { harness: string }>(harnesses: H[], profiles: P[], projectProfiles: P[]): { harness: H; fromProject: boolean; profiles: P[] }[] {
  return harnesses
    .flatMap((harness) =>
      [false, true].map((fromProject) => ({ harness, fromProject, profiles: (fromProject ? projectProfiles : profiles).filter((p) => (p.harness || "builtin") === harness.id) })),
    )
    .filter((g) => g.profiles.length > 0);
}
