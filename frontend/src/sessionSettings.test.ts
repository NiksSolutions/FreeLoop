import assert from "node:assert/strict";
import { test } from "node:test";
import type { Rule, Session, SessionOption } from "./api.ts";
import { folderRows, foldersNote, isProtectRule, rememberedElsewhere, runsOnRows, userProtected } from "./sessionSettings.ts";

const base = {
  id: "s",
  harnessId: "builtin",
  profileId: "",
  providerId: "demo",
  model: "demo-model",
  effort: "",
  optimizer: "",
  workflow: "",
  projectRoot: "/code/app",
  worktree: "",
  worktreeBranch: "",
} as unknown as Session;

const option = (id: string, category: string): SessionOption => ({ id, name: id, category, current: "x", choices: [], custom: false }) as unknown as SessionOption;

const names = { harness: "Built-in agent", profile: "Default", provider: "Demo", optimizer: "", workflow: "" };

// GUI-055 (issue 093): what Runs on lists for each harness, beside the controls the
// engine offers for it.
test("Runs on names the built-in agent's provider, and leaves model and effort to their controls", () => {
  const rows = runsOnRows(base, names, [option("model", "model"), option("effort", "thought_level")]);
  assert.deepEqual(
    rows.map((r) => [r.label, r.value]),
    [
      ["panel.info.harness", "Built-in agent"],
      ["settings.defaults.profile", "Default"],
      ["settings.defaults.provider", "Demo"],
      ["composer.workflow", "Off"],
      ["composer.optimizer", "Off"],
    ],
  );
});

test("without their controls, the model and the effort are rows", () => {
  const rows = runsOnRows({ ...base, effort: "low" }, names, []);
  const value = (label: string) => rows.find((r) => r.label === label)?.value;
  assert.equal(value("settings.defaults.model"), "demo-model");
  assert.equal(value("profiles.effort"), "low");
  // No effort chosen: the profile's.
  assert.equal(runsOnRows(base, names, []).find((r) => r.label === "profiles.effort")?.value, "The profile's");
});

test("an external agent has no provider row, and names its optimizer and workflow", () => {
  const agent = { ...base, harnessId: "claude-code", providerId: "", model: "agent-large", optimizer: "rtk", workflow: "afk" } as Session;
  const rows = runsOnRows(agent, { ...names, harness: "Claude Code", optimizer: "RTK", workflow: "Plan, slice, run AFK" }, [option("model", "model")]);
  assert.equal(rows.some((r) => r.label === "settings.defaults.provider"), false);
  assert.equal(rows.find((r) => r.label === "composer.optimizer")?.value, "RTK");
  assert.equal(rows.find((r) => r.label === "composer.workflow")?.value, "Plan, slice, run AFK");
});

test("Folders shows the session's folder, and a worktree's project and branch", () => {
  assert.deepEqual(
    folderRows(base).map((r) => [r.label, r.value, r.code]),
    [["panel.settings.folder", "/code/app", true]],
  );
  const wt = { ...base, worktree: "/code/.worktrees/app-x", worktreeBranch: "freeloop/x" } as Session;
  assert.deepEqual(
    folderRows(wt).map((r) => [r.label, r.value]),
    [
      ["panel.settings.folder", "/code/.worktrees/app-x"],
      ["panel.info.project", "/code/app"],
      ["panel.settings.worktreeBranch", "freeloop/x"],
    ],
  );
});

// ENV-011 (issue 095): git, the Diff tab, checkpoints and @ mentions follow the session's
// own folder, which the group says, and with folders added says they are left out.
test("Folders says what follows the session's own folder", () => {
  assert.equal(foldersNote(base), "panel.settings.oneFolder");
  assert.equal(foldersNote({ ...base, folders: [] } as Session), "panel.settings.oneFolder");
  assert.equal(foldersNote({ ...base, folders: ["/code/lib"] } as Session), "panel.settings.ownFolderOnly");
});

// ENV-011 (issue 097): a project's remembered folders the session does not have are
// listed apart, so they can be forgotten from here too.
test("remembered folders not in the session are listed apart", () => {
  assert.deepEqual(rememberedElsewhere(["/code/lib"], ["/code/lib", "/code/docs"]), ["/code/docs"]);
  assert.deepEqual(rememberedElsewhere([], []), []);
  assert.deepEqual(rememberedElsewhere(["/code/lib"], ["/code/lib"]), []);
});

// SEC-022 (issue 094): the paths the user protected are deny rules with every tool on a
// path; those of the session and of every session can be removed here, the session's first.
test("protected paths are the user's deny rules on a path for every tool", () => {
  const rule = (over: Partial<Rule>) => ({ effect: "deny", tool: "*", path: "private/**", scope: "session", ...over }) as Rule;
  assert.equal(isProtectRule(rule({})), true);
  assert.equal(isProtectRule(rule({ effect: "allow" })), false);
  assert.equal(isProtectRule(rule({ tool: "write_file" })), false);
  assert.equal(isProtectRule(rule({ path: "", command: "git push" })), false);
  const list = userProtected([rule({ path: "/etc/x/**", scope: "global" }), rule({ scope: "project" }), rule({}), rule({ tool: "shell", path: "", command: "rm" })]);
  assert.deepEqual(
    list.map((r) => [r.path, r.scope]),
    [
      ["private/**", "session"],
      ["/etc/x/**", "global"],
    ],
  );
});
