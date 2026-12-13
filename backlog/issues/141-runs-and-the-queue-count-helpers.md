---
title: A run and the queue count a session's helpers
status: done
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

## Done
- A task's `taskState` is done only when its session has no turn running or queued and `helpersPending` finds no helper working, waiting for the user, or not yet told. An AFK run follows its issue's task, so it reviews an issue only then. A helper waiting for the user counts as not done, so a run waits for the user's answer to a helper as it does for one to the issue's own session.
- A race the race detector found: a task was called done in the instant between a report marking a helper told and queuing its turn. `reportHelpers` counts the reports it is making ready, and `helpersPending` reads that count last; `taskState` reads the helpers before the turn. 30 race runs of the queue test passed after.
- A run's cost and the Usage page's runs take an issue's helpers, and its merge sessions' helpers, with the issue (`stepSessionsWith`).
- `StopAFK` stops the helpers of the run's sessions in progress, in a run of one issue at a time too, where the working session itself is still left to finish.
- The scripted demo agent starts a helper for an AFK issue carrying `scripted.HelperMarker`, and plays a helper whose prompt starts `# Helper:` (asking first with `Ask first.`); issue 143's app check can use it.
- `make check-app` failed in its terminal step on this machine, on `main` without this issue too; with that step skipped locally it passed in full, its AFK run steps included.
