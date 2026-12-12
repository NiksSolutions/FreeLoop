---
title: A parallel run goes on after the app was stopped
status: done
type: afk
blockedBy: [126-a-merge-session-for-what-cannot-be-fast-forwarded]
prd: parallel-afk-runs
---

## What
An app stopped or crashed in the middle of a parallel run goes on from what its record and git say: no issue is started twice, no merge is done twice, and a merge found half done is finished by one merge session.

## Acceptance
- A step saved as starting whose task or session exists runs on; one whose task was never made is queued once.
- Stopped after a fast-forward and before the save of it: the next tick sees the branch contained in the run's branch and counts it, starting nothing.
- Stopped while a merge session works: after the restart there is one merge session for that issue at most, and the merge counts from git.
- A run's worktree left with a merge in progress and no live merge session gets one merge session to finish it.
- Stopped after the merge and before archiving: the session is archived on the next tick.
- A failed save of the run's record starts nothing it could not record.

## Notes
- The serial run's pattern (`afk_starting_test.go`, `recoverStarting`): save the intent before the act, and read the truth back from the queue, the store and git.
- NFR-REL-005 holds as it is: sessions are in the crash ledger already.

## Done
- New here: one more merge session after one cut off ("Merge <issue> again", told to finish a merge in progress), a merge counted from git however its session ended (a merge session that ended in an error counted as failed before, merged or not), and an archive done on a later tick, for an ended run too. The rest held already and is now tested.
- "Cut off" is a merge session whose last turn ended as cancelled. The next start records that for a turn the app stopped or was killed under; a turn the user stopped is the same, so stopping a merge session by hand also gets one more. Once only: the step keeps that it was retried.
- The restart is tested by closing an engine in order while a merge session waits for an approval and opening another on the same data folder. A killed process was not tried; the next start's recovery ends its open turn as cancelled, which is the state the test reaches.
- The merge left in progress is made by hand in the test: a real conflict in the run's worktree, the earlier session recorded as cut off.
- The app's own prompt for a merge now says to finish a merge in progress rather than start another; a workflow file with a merge prompt of its own should say so too.
