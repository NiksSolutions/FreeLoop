---
title: Helpers leave the check to their parent
status: done
type: afk
blockedBy: [164-a-failed-check-goes-back-to-the-agent]
prd: check-at-the-end
---

## What
A helper's turn runs no check of its own. When a helper changed files, its parent's next turn to end runs it, also when the parent changed nothing itself.

## Acceptance
- A helper that changes a file ends without a check.
- A parent that waits for that helper within its turn has the check run when its own turn ends.
- A parent that was idle when the helper ended has it run at the end of the turn that reports the helper.
- A review, which only reads, runs none.
- The same holds for the built-in agent's `task`.

## Notes
- PRD open question 2.
- The turn that reports a helper starts after the helper's changes, so its own checkpoint already has them: compare with the last state a check saw.

## Done
- `turn_check` keeps the tree of the files a check passed or failed on. The turn that reports a helper is compared with the last of them, and before any check with the state the session's first turn found (`lastChecked`). It is read from the transcript, so it holds after a restart.
- A turn of the parent's that ends while a helper works runs no check either. It would judge what the helper is in the middle of, and send the parent after it. The turn that reports the helper runs it, for the parent's own changes too, and the notice of the helpers still working says so. This goes a step further than open question 2 of the PRD, for its reason.
- A helper that changed nothing costs no check, and an AFK run counts the result from before it.
- Without checkpoints the helpers' tool calls are read as the parent's are.
- Found on the way: a helper that settled while its parent's check ran for more than ten seconds was not reported to the parent until the app started again. The parent is now told when its check is over and not when its turn is.
