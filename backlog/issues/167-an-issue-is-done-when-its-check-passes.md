---
title: An AFK issue is done only when its check passes
status: open
type: afk
blockedBy: [164-a-failed-check-goes-back-to-the-agent]
prd: check-at-the-end
---

## What
In an AFK run of a project with a check, an issue counts as done when its file says so and the check passes. One whose check still fails after the last round is a failed issue, with that as its reason on the Board.

## Acceptance
- An issue marked done whose check passes goes to its review as today.
- An issue marked done whose check still fails after the last round is failed: a serial run stops, and a run of several winds down.
- A check that ran out of time or could not start fails the issue too, with that reason.
- An app stopped during the check runs it again when it comes back, before the issue counts.
- A session that ended without changing files, or before the project had a check, does not count as passed: the check runs once for it.
- A merge session's check still failing after the last round is a failed merge.
- A project without a check runs as today, and the existing runs' tests pass unchanged.

## Notes
- PRD decision 4; open question 1 for the merge.
- `taskState` reads a task as done from an idle session whose last turn ended. After a crash during a check that is true although no check ran, so the step needs the check's result and not the turn's end.
- The issue's file says done in the run's worktree even when the check fails. Look at what reads it later: the next run, Send back (WFL-016) and the issues it unblocks.
- Update WFL-005's and WFL-007's text in the same commit.
