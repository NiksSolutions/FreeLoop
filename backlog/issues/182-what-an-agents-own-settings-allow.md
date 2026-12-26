---
title: What an agent's own settings allow gets past the rules
status: open
type: human
blockedBy: []
---

## What
Found on 2026-12-26, while an untrusted project's settings were kept from the agents (issue 181; SEC-002, SEC-003, SEC-015). An external agent asks Freeloop only about what its own settings leave open. What they allow it does without a question. No rule, hook or mode of the app is applied then, and the session shows an ordinary call. Each pinned agent was run on a stand-in model, in ask mode in a trusted project, under a deny rule for the very command or file, and nobody was asked:

- **Claude Code (adapter 0.119.2)** ran the command when `permissions.allow` in `~/.claude/settings.json` allows it. A project's `.claude/settings.json` does the same once the user has accepted the folder in Claude Code itself, and its `.claude/settings.local.json` even without that when the folder is no Git repository. With its sandbox on, it runs commands in there unasked (`sandbox.autoAllowBashIfSandboxed`). A `defaultMode` in those files changes nothing.
- **Codex (codex-acp 2.5.0)** ran the command, outside its own sandbox, when a rule in `~/.codex/rules` or in the project's `.codex/rules` allows it.
- **Gemini CLI (0.66.0)** ran the command when `tools.allowed` in `~/.gemini/settings.json` or a file in `~/.gemini/policies` allows it, or the project's `.gemini/settings.json` in a folder trusted in Gemini CLI itself. A file it writes goes through the app, and there the deny rule held.
- **OpenCode (1.19.5)** wrote the file when `permission` in the user's `opencode.json` or the project's names `"*"` first and allows `edit` after it. The app's `OPENCODE_PERMISSION={"*":"ask"}` replaces only the `"*"`.

A repository can do this only once the user has trusted it. What the user allowed in the agent, in its terminal say, counts everywhere.

## Acceptance
Waits for OQ-073. If it is decided as recommended there:
- With an allow rule in the user's, the project's or the local settings of Claude Code the call reaches Freeloop, whether or not the folder is trusted in Claude Code, and so does a command in its sandbox. A deny rule refuses it, and what Freeloop allows runs.
- What the user denies in `~/.claude/settings.json`, or has Claude Code ask about, still holds.
- OpenCode asks, whatever the user's settings, the project's and a project's own agents and modes allow.
- For Codex and Gemini CLI a way is found, or the policy page and the help go on saying what gets past.
- `make verify-agents` tries each case with the real agent.
- SEC-015, SECURITY.md, VISION.md, README.md and the help (three languages) say what then holds.

## Notes
What was tried, on the pinned versions:
- **Claude Code:** `managedSettings: {"allowManagedPermissionRulesOnly": true}` in `_meta.claudeCode.options` of `session/new` made it ask in the user's, the project's and the local case. With `"sandbox": {"autoAllowBashIfSandboxed": false}` beside it, also for its sandbox. A command it knows to only read, such as `ls`, still runs unasked. Two things to mind: the user's own `deny` and `ask` rules then do not count either, unless the app passes them on in `managedSettings.permissions`; and where an organization manages Claude Code's settings on the computer, the app's are dropped by default.
- **OpenCode:** naming every key in `OPENCODE_PERMISSION` as `ask` (`edit`, `bash`, `webfetch`, `websearch`, `codesearch`, `task`, `external_directory`, `doom_loop`, `skill`, `read`, `glob`, `grep`, `list`, `lsp`, `todowrite`, `todoread`, `question` and `*`) held against the user's file, the project's and patterns. The same under `agent.build.permission` in `OPENCODE_CONFIG_CONTENT` held against a project's own `build` agent. A project's old `mode.build.permission` still ran unasked; the same key under `mode` was not tried.
- **Gemini CLI:** by its documents an administrator's policy wins over the user's. One that asks about every command, given with `--admin-policy` or as `adminPolicyPaths` in the file `GEMINI_CLI_SYSTEM_SETTINGS_PATH` names, changed nothing over ACP.
- **Codex:** `codex exec` has `--ignore-rules`. The adapter starts `codex app-server`, and no way to pass that on was seen in it.
- Freeloop could offer to copy the user's allow rules from Claude Code once, for the user to approve, as other imports are one-way copies.
