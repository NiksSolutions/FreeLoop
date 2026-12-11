---
title: A parallel run goes on after the app was stopped
status: open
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
