---
title: "Runs and the Board: a missing cost line, an issue deleted under a run, a file left by a failed add"
status: open
type: afk
blockedBy: []
---

## What
From the review of 2026-12-23, at 5d890ad (WFL-015, GUI-016, WFL-004), each reproduced with a failing test.
- **A pull request drafted from a parallel run's own session has no cost line** (`internal/engine/runcost.go`): the lookup knows the issues' sessions, not the run's.
- **An issue a run works on can be deleted from the Board** (`internal/engine/backlog.go`): `RemoveIssue` checks the issue's `Run`, which `changeBacklog` never fills in.
- **"Add issue" leaves its file when the commit fails**: trying again makes a second one, and the uncommitted file then keeps a run from starting.

## Acceptance
- The cost line of a parallel run's pull request covers the whole run.
- Deleting an issue a run works on, or has queued, is refused, naming the run.
- A failed add leaves the folder as it was.
- Tests for each.
