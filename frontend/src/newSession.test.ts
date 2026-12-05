import { test } from "node:test";
import assert from "node:assert/strict";
import { profileGroups, startingEnvironment, startingModel, startingProfile, suggestedEnvironment } from "./newSession.ts";

const defaults = { providerId: "openrouter", model: "anthropic/claude-sonnet-5-5", environmentId: "ci", profileId: "reviewer" };
const providers = [
  { id: "demo", builtin: true, defaultModel: "scripted" },
  { id: "ollama", builtin: false, defaultModel: "qwen3:8b" },
  { id: "openrouter", builtin: false, defaultModel: "openai/gpt-5.5" },
];

// SET-004: a new session starts on the defaults, with nothing to choose.
test("the form starts on the configured provider, model, profile and environment", () => {
  assert.deepEqual(startingModel(providers, defaults), { providerId: "openrouter", model: "anthropic/claude-sonnet-5-5" });
  assert.equal(startingProfile(defaults, "default"), "reviewer");
  assert.equal(startingEnvironment(defaults), "ci");
  // A project without defaults of its own keeps them.
  const plain = { defaultEnvironmentId: "", defaultProfileId: "" };
  assert.equal(startingProfile(defaults, "default", plain), "reviewer");
  assert.equal(startingEnvironment(defaults, plain), "ci");
});

test("without defaults the form starts on the user's own provider and the fallbacks", () => {
  assert.deepEqual(startingModel(providers), { providerId: "ollama", model: "qwen3:8b" });
  assert.deepEqual(startingModel(providers.slice(0, 1)), { providerId: "demo", model: "scripted" });
  assert.deepEqual(startingModel([]), { providerId: "", model: "" });
  // A default provider that is gone, or a default model of another provider, is not used.
  assert.deepEqual(startingModel(providers, { ...defaults, providerId: "gone" }), { providerId: "ollama", model: "qwen3:8b" });
  // The provider left at the first in the list: the default model goes with it, as the
  // engine starts a handoff (TestAHandoffToAProfileWithoutAProviderTakesTheDefaults).
  assert.deepEqual(startingModel(providers, { ...defaults, providerId: "" }), { providerId: "ollama", model: "anthropic/claude-sonnet-5-5" });
  assert.equal(startingProfile(undefined, "claude-code"), "claude-code");
  assert.equal(startingEnvironment(undefined), "");
  assert.equal(startingEnvironment(undefined, { defaultEnvironmentId: "", defaultProfileId: "" }), "local");
});

// HRN-004: the profile list is grouped by harness, with the project's default chosen.
test("profiles are grouped by harness, and a project's default is preselected", () => {
  const project = { defaultEnvironmentId: "docker", defaultProfileId: "tests-first" };
  assert.equal(startingProfile(defaults, "default", project), "tests-first");
  assert.equal(startingEnvironment(defaults, project), "docker");
  const harnesses = [{ id: "builtin" }, { id: "claude-code" }, { id: "gemini" }];
  const profiles = [
    { id: "default", harness: "" },
    { id: "claude-code", harness: "claude-code" },
    { id: "reviewer", harness: "builtin" },
    { id: "elsewhere", harness: "not-installed" },
  ];
  const projectProfiles = [{ id: "tests-first", harness: "" }];
  const groups = profileGroups(harnesses, profiles, projectProfiles).map((g) => [g.harness.id, g.fromProject, g.profiles.map((p) => p.id)]);
  assert.deepEqual(groups, [
    ["builtin", false, ["default", "reviewer"]],
    ["builtin", true, ["tests-first"]],
    ["claude-code", false, ["claude-code"]],
  ]);
  assert.deepEqual(profileGroups(harnesses, [], []), []);
});

// SET-002: the environment a trusted project's .freeloop/ suggests is preselected for
// that project only; the engine leaves it out where the user chose a default.
test("a project's suggested environment is preselected for that project", () => {
  const project = { id: "p1", defaultEnvironmentId: "local", defaultProfileId: "" };
  const settings = { projectId: "p1", environment: "sandboxed" };
  const suggested = suggestedEnvironment(project, settings);
  assert.equal(suggested, "sandboxed");
  assert.equal(startingEnvironment(defaults, project, suggested), "sandboxed");
  // None suggested: the project's default as before.
  assert.equal(startingEnvironment(defaults, project, suggestedEnvironment(project, { projectId: "p1", environment: "" })), "local");
  // Settings still those of the folder before, or of none, suggest nothing.
  assert.equal(suggestedEnvironment(project, { projectId: "p0", environment: "docker" }), "");
  assert.equal(suggestedEnvironment(project, null), "");
  assert.equal(suggestedEnvironment(undefined, settings), "");
  // Before a project is chosen, a suggestion changes nothing.
  assert.equal(startingEnvironment(defaults, undefined, "sandboxed"), "ci");
});
