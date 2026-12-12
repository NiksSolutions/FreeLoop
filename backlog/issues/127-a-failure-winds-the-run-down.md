---
title: A failure winds a parallel run down
status: done
type: afk
blockedBy: [126-a-merge-session-for-what-cannot-be-fast-forwarded]
prd: parallel-afk-runs
---

## What
In a parallel run, a failed issue, a failed merge or a reached budget no longer ends the run on the spot. The run starts nothing new, lets the issues in flight finish, be reviewed and merged, and then stops with the first reason. The Board's run line says it is winding down and why. Stop still cancels everything at once; Pause starts nothing new and lets work in flight go on.

## Acceptance
- With two issues working, one session failing lets the other finish, be reviewed and merged, and then the run stops with the failed issue's reason.
- After the failure no new issue starts, also when one is unblocked and a slot is free.
- A failed merge winds down the same way: an issue still working finishes and is merged if it can be; the failed one's branch and worktree stay.
- A reached budget winds the run down; while what was spent cannot be read, the run starts nothing new and does not stop (PRV-017).
- Stop cancels every working, review and merge session of the run and ends it at once.
- Pause starts no new issue and no new merge; a session already working goes on; resuming picks up where it was.
- A second failure while winding down does not replace the first reason.
- The run line's words while winding down (frontend test).

## Notes
- PRD decisions 9 and 10. A serial run (1 at once) stops as it does today.
- The failed issue's card is back in Backlog with "The run stopped here", as today; with several failures each failed card has it.
- Update WFL-007's "as built" and WFL-005's stop conditions where they differ for a parallel run.

## Done
- The run's record keeps why it winds down (`winding`), the first reason only; with nothing left in progress the run stops with it.
- An issue queued whose session had not started when the run began to wind down is taken back, its task off the queue: it is not a step the run stopped at.
- A failed merge leaves the run's worktree as its session left it. If that is a merge half done, the merges after it fail on it and keep their branches too; the engine does not undo it, since unmerged work stays as it is (PRD, decision 9).
- Stop: a run of several issues at once stops the turns of its sessions. A run of one issue at a time is as it was, its working session going on until its turn ends, unfollowed; the PRD's "as in a serial run" was wrong about that, and the serial run was not changed.
- The reached-budget test has no session in flight (the queue is paused in it): it shows the run winding down and stopping with the budget named. That spend that cannot be read holds the run without stopping it is `nextIssue`'s code for both kinds of run, tested for one issue at a time (`TestAFKRunHoldsWhenBudgetSpendCannotBeRead`).
- A failed merge followed by a merge that succeeds is not tested: which issue finishes first is not the test's to choose.
