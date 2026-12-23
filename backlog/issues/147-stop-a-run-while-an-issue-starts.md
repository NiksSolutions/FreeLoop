---
title: "Stopping an AFK run while an issue starts does not stop that issue"
status: done
type: afk
blockedBy: []
---

## What
From the review of 2026-12-23, at 5d890ad (WFL-005, WFL-007, SES-025), reproduced with failing tests for a run of one issue at a time and a parallel one.
- **The issue's agent still starts, edits and commits** when Stop comes while its session is being set up (a worktree, a container, a hook). `StopAFK` (`internal/engine/afk.go`) only takes the task off the queue when the step has no session yet, and `startTask` (`queue.go`) starts outside the lock and never looks again.
- **A session already at work is missed** when the run has not recorded it in its step yet (parallel runs).

## Acceptance
- After `StopAFK` returns, no session of the run sends a prompt: one being set up ends without one, and one at work whose step does not name it yet is stopped.
- The task and the step say stopped, not failed.
- Tests that hold a setup open with a hook or a setup script, stop, then let it go, for a serial and a parallel run.
