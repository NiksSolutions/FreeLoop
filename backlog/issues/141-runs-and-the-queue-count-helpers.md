---
title: A run and the queue count a session's helpers
status: open
type: afk
blockedBy: [139-a-helper-reports-to-an-idle-parent]
prd: helper-sessions
---

## What
A queued task and an AFK issue are not done while their session's helpers work, and what the helpers cost counts with the issue.

## Acceptance
- A queue task whose session's turn ended with a helper working is still running; it is done when the helper has settled and the report's turn has ended.
- An AFK run does not start an issue's review while the issue's helpers work.
- A run's cost counts an issue's helpers with the issue.
- Stopping a run stops its sessions' helpers.

## Notes
- PRD decision 12.
