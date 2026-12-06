---
title: An unreadable agent settings file counts as one with hooks (1.0.2)
status: done
type: afk
blockedBy: []
prd: fixes-after-the-1-0-review
---

## What
In an untrusted project, an agent's settings file that cannot be read (too large, no permission) is treated as one that has hooks, so the agent is refused or its hooks turned off as for a file that has them.

## Acceptance
- A settings file over the read limit with a `hooks` key refuses the session in an untrusted project.
- A missing file refuses nothing.

## Notes
- `repoHooks` in `internal/harness/acp/acp.go`. The check stays at session start.

## 2026-12-06
- Done. `repoHooks` (`internal/harness/acp/acp.go`) counts a settings file it cannot read, for any reason but its not being there, as one with hooks, so in an untrusted project the agent does not start and the refusal names the file. A folder named there that cannot be listed counts the same way, since reading it as a file fails too. `TestRepoHooksKeepAnAgentFromStarting` covers a file over the 10 MB read limit and one the app may not read (mode 0; skipped on Windows and as root, where the mode does not stop a read); its "no hooks" case is the missing file. Both new cases fail without the change. Claude Code's hooks were already off in an untrusted project through its settings, so nothing changes for it.
