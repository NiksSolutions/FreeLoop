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

// startingEnvironment is the environment the form preselects: the one the chosen
// project's .freeloop/settings.yaml suggests, else the project's default, else the
// configured default, else the local one. Before a project is chosen, empty leaves it to
// the engine. The engine suggests one only for a trusted project and only where the
// user chose no default environment (SET-002), so the user's own choice wins. Every project
// begins with the local one, which is no choice of the user's, here as in the engine: else
// the sandbox as the default in Settings would hold for no project (ENV-012).
export function startingEnvironment(defaults: Defaults | undefined, project?: ProjectDefaults, suggested?: string): string {
  if (!project) return defaults?.environmentId ?? "";
  const own = project.defaultEnvironmentId === "local" ? "" : project.defaultEnvironmentId;
  return suggested || own || defaults?.environmentId || "local";
}

// sandboxedEnvironment is the environment the form offers to a session that would run on the
// open computer: the app's own sandboxed one, else the first of the user's (ENV-012).
export function sandboxedEnvironment<E extends { id: string; kind: string; sandbox?: { enabled: boolean } | null }>(environments: E[]): E | undefined {
  const sandboxed = environments.filter(isSandboxed);
  return sandboxed.find((e) => e.id === "sandboxed") ?? sandboxed[0];
}

// isSandboxed reports an environment whose sessions run in a sandbox.
export function isSandboxed(e?: { kind: string; sandbox?: { enabled: boolean } | null }): boolean {
  return e?.kind === "local" && !!e.sandbox?.enabled;
}

// suggestedEnvironment is the environment the form marks as the project's suggestion:
// the engine's, when the settings it read are the chosen project's.
export function suggestedEnvironment(project?: { id: string }, settings?: { projectId: string; environment?: string } | null): string {
  return project && settings?.projectId === project.id ? (settings.environment ?? "") : "";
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
