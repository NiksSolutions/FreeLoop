---
title: Helpers leave the check to their parent
status: open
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
