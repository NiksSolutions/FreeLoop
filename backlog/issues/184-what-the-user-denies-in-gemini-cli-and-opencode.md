---
title: What the user denies in Gemini CLI's and OpenCode's own settings stays denied
status: open
type: human
blockedBy: []
---

## What
Found on 2026-12-27 with the pinned agents, while they were made to ask about what their own settings allow (issue 182; SEC-002, SEC-015). The rule the app gives each of them comes before all of its own, so it replaces what the user denies there as well as what they allow:
- **Gemini CLI (0.66.0)** asks about what a rule in `~/.gemini/policies` denies, and in bypass mode it ran the command. It asks about a command named in `tools.exclude` too (`run_shell_command(touch)`). A tool excluded as a whole, or left out of `tools.core`, stays off.
- **OpenCode (1.19.5)** asks about what `permission` denies, for all or for its agent `build`, and about a tool turned off with `"tools": {"bash": false}`, and in bypass mode it ran the command.
- What Claude Code's settings deny is passed on and holds (`internal/harness/acp/ownrules.go`).

In 1.2.0 some of these held: a rule of Gemini CLI's, and OpenCode's where `permission` names `"*"` first or the denial is the agent `build`'s. The others were asked about there already. The policy page and the help say what is so now, and to deny it in Freeloop too.

## Acceptance
- With each of the denials above the pinned agent does not run the command, in ask and in bypass mode, and nobody is asked. A trusted project's count too, as far as the agent goes by them.
- What the same settings allow is still asked about: `TestAnAgentsOwnSettingsAllowNothing` passes as it is.
- Settings the app cannot read keep the agent from starting, as for Claude Code.
- `make verify-agents` tries it. The presets' notes, the help (three languages) and SECURITY.md say what then holds.

## Notes
- **OpenCode** goes by the last rule that fits a call. A denial handed on has to stand after the app's `**`, under a name of its own, as `tas?` stands for `task`: `bas?` for `bash`. Of "deny all but `git *`" the exception has to follow it, as `ask`. `opencode debug config` should print its settings put together (not tried); it would run before each start, and what it runs of a trusted project's has to be looked at.
- **Gemini CLI** puts an administrator's rules before the user's whatever their priority, so a denial has to be in the app's rule file, written for the session then and not for the preset. Reading the user's rule files takes a TOML reader, which the app does not have. A new dependency is the user's to decide, which is why this issue is for a person.
