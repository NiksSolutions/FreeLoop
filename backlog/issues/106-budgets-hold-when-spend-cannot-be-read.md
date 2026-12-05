---
title: Budgets hold when spend cannot be read (1.0.1)
status: open
type: afk
blockedBy: []
prd: fixes-after-the-1-0-review
---

## What
When the spend behind budgets cannot be read, the queue starts no task and an AFK run starts no next issue, and each says that is why. The next pass tries again.

## Acceptance
- With the usage read failing, the queue's pass starts nothing and a waiting task's reason is "Waiting: spend could not be read" (in each language), not a budget's name.
- With the usage read failing, an AFK run does not start its next issue and a task of it that waits keeps waiting.
- When the read works again, the next pass starts the task.

## Notes
- The discarded errors are at `budgetStates`' callers in `internal/engine/queue.go` and `afk.go` (two places).
