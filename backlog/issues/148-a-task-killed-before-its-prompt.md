---
title: "A task whose session was made but never prompted is running for ever"
status: done
type: afk
blockedBy: []
---

## What
From the review of 2026-12-23, at 5d890ad (SES-025, WFL-005), reproduced with a failing test; the same in reviews was read in the code only.
- **After a crash between creating a task's session and sending its prompt, the task reads `running` for good** (`taskState` in `internal/engine/queue.go`): the session has no turn that could end. It holds a place in the queue, even once its run was stopped. Reviews of an AFK run (`afk.go`) have the same gap.

## Acceptance
- On start, a task (or a review) whose session has no `turn_started` gets its prompt, or goes back to waiting with that session not left behind.
- A stopped run holds no place in the queue.
- Tests that open an engine on data left at that moment.
