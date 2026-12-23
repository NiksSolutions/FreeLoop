---
title: "AFK runs: a blocked issue starts before its blocker's work is there, and work on another branch counts as done"
status: done
type: afk
blockedBy: []
---

## What
From the review of 2026-12-23, at 5d890ad (WFL-005, WFL-007), both reproduced with failing tests.
- **An issue starts while its blocker's merge is still in conflict** (`internal/engine/afkparallel.go`): the backlog is read from the run's checkout, where the merge already shows the blocker as done, so the issue starts from a commit without its work.
- **An issue committed on another branch counts as done and merged** (`finishIssue`, `fastForward`): when the agent switched branch, the run reports success, and its own branch has none of the work.

## Acceptance
- An issue starts only once what blocks it is in the commit it starts from.
- A step whose session is not on its own branch when it ends stops with a reason naming both branches; nothing is merged and nothing is lost.
- Tests for each, and one that a run with neither is unchanged.
