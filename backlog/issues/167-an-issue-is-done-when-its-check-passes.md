---
title: An AFK issue is done only when its check passes
status: done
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

## Done
- `internal/engine/afkcheck.go`: `checkHolds` reads the last `turn_check` of an issue's session, or of a merge's, and says why it does not hold. Without a result that counts it has the check run in the session (`startCheck`), with its rounds; those run also when a round changes nothing.
- A failed issue's file is opened again in the worktree, in a commit of its own, or uncommitted when the session had not committed the file. So the next run, what waits on the issue and a merge of the run's branch do not take it for done. Send back is for issues that wait for QA, which a failed one does not.
- Stopping the check or a round by hand fails the issue: it is the user who stopped it.
- A project's own check that waits for approval, or has a mistake in it, fails the issue rather than let it count by the agent's word. Issue 168 names it before the start.
- With the check switched off for the session (166) the issue counts by its file, and its step says "Not checked".
- After a merge that fails its check the run merges nothing more: each would be a paid session that fails with it. Those issues keep their branches.
- A check the app was killed under is recorded as cut off also when a run had asked for it (`readTail`).
