---
title: An untrusted project's own settings run programs in Claude Code and other agents
status: done
type: afk
blockedBy: []
---

## What
Found on 2026-12-26, while goose was kept from an untrusted project's plugins (issue 178; SEC-006), by running each pinned agent on a stand-in model in a repository made for it, in ask mode, in a project nobody had trusted. Version 1.1.1 does the same.
- **Claude Code starts the servers of a repository's `.mcp.json` by itself**, as the session starts: those in the project's folder and in the folders above it. The repository needs no other file for it.
- **Its `.claude/settings.json` runs commands and says where requests go.** An `apiKeyHelper` there ran as the session started, and `awsAuthRefresh`, `awsCredentialExport` and `gcpAuthRefresh` ran once the same file chose that provider. With `ANTHROPIC_BASE_URL` in its `env` the server named there got the conversation and the user's API key. The app turned off the project's hooks and nothing else.
- **OpenCode** starts the servers and plugins `opencode.json` names and the plugins and tools in `.opencode/`, from the project's folder and each above it up to the top of its Git repository. What `permission` allows there runs unasked.
- **Codex** takes every folder for a trusted one, since its adapter tells it so: a server in `.codex/config.toml` started, and a rule in `.codex/rules` had a command run out of its sandbox with nobody asked.
- **Copilot CLI** runs the hooks at the top of the repository when the project is a folder inside it. The app looks for them in the project's folder alone.
- Gemini CLI ran nothing, unless the user had trusted the folder in Gemini CLI itself. Cortex Code was not tried: it needs Snowflake's service.

## Acceptance
- In an untrusted project Claude Code takes the user's own settings and nothing of the project's: no server of a `.mcp.json`, no helper, no `env`, no `CLAUDE.md`. What the user set in `~/.claude` and the skills the app gives it reach it as before.
- Codex and OpenCode do not start in an untrusted project while it has such files, and the message names them. A file in a folder above counts for OpenCode and Copilot CLI, up to the top of the project's Git repository, and not one in the user's home folder.
- The trust prompt names each of these files, and says of none that Freeloop's policy still decides where it does not.
- Once the user trusts the project, or takes trust back, an agent that is running starts again when it is idle, so that it goes by the new answer.
- In a trusted project every agent works as before.
- `make verify-agents` starts each real agent in such a repository, untrusted and trusted.
- The help (three languages), SEC-006 in REQUIREMENTS.md and SECURITY.md say what holds, and which agents still read an untrusted project's `AGENTS.md` and skills by themselves.

## Notes
- Claude Code's adapter asks for the user's, the project's and the local settings (`settingSources`), and a client's own value in `_meta.claudeCode.options` wins. With the user's alone nothing of the above ran.
- OpenCode has two variables for this, `OPENCODE_DISABLE_PROJECT_CONFIG` and `OPENCODE_PURE`; under each a project's plugins still ran at the first message. Codex's adapter has none. Not starting is what is left.
- `internal/harness/acp/project.go` says what keeps an agent from starting, and the trust prompt lists the same.

## Done
- `leaveProject` in `internal/harness/acp/acp.go` has Claude Code go by the user's settings alone in an untrusted project. Codex and OpenCode do not start there (`repoRuns` in their presets), and Copilot CLI and Cortex Code count what is in the folders above too.
- `make verify-agents` starts Claude Code, Codex, OpenCode, goose and Copilot CLI in such a repository, untrusted and trusted. Cortex Code could not be tried; its places are the ones its documents name.
- Not covered, and said in SECURITY.md: agents from the ACP registry, whose places nobody has named; what a project's own Claude Code agents and skills bring with them once the project is trusted, which the prompt does not list; `AGENTS.md` and skills, which four agents still read in an untrusted project.
- Found on the way: what an agent's own settings allow in a trusted project, or in the user's home folder, is not asked, so a deny rule does not hold for it (issue 182).
