---
title: An unreadable agent settings file counts as one with hooks (1.0.2)
status: open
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
