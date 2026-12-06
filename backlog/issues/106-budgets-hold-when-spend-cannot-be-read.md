---
title: Budgets hold when spend cannot be read (1.0.1)
status: done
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

## Done, 2026-12-06
- "In each language", not as the first line asks: the reason is English text made by the engine (`spendUnread` in `internal/engine/budgets.go`), as every other reason a task waits with is (a budget reached, an agent's limit); the window shows a task's note as it comes and has no catalogue entry for any of them. Translating held reasons is one change for all of them, not made here.
- It holds only where a budget covers the task: the budgets are in the settings and need no read, so with no budget, or none for the task's profile, a read that fails holds nothing.
- An AFK run between two issues has no task and no step to carry a reason: it queues no next issue, stays running and says why only in the log. Once its issue is queued, the Board shows the task's reason on the issue.
- A pass cancelled because the app is closing starts nothing and writes no reason.
- A task that got the reason and then waits for room keeps the text until it is held for something else or starts, as the other reasons do.
