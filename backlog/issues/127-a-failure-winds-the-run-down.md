---
title: A failure winds a parallel run down
status: open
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
