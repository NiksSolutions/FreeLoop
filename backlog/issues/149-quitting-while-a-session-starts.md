---
title: "Quitting while a session starts is recorded as a failure"
status: open
type: afk
blockedBy: [148-a-task-killed-before-its-prompt]
---

## What
From the review of 2026-12-23, at 5d890ad (SES-012, SES-025, WFL-005), reproduced with failing tests for each.
- **A run stops as failed** when the app quits while an issue's session, or a review's, is being set up (`internal/engine/queue.go`, `afk.go`, `afkparallel.go`): the cancelled context's error is saved as the task's.
- **The other issues of a parallel run fail with it.**
- **A schedule's run is lost** (`schedules.go`): `LastRun` is saved although no prompt was sent, so the next start does not catch it up.

## Acceptance
- Once the engine closes, no task, step, review or schedule records an outcome. After the next start each goes on or starts again.
- A schedule due while the app quits runs after the next start, as SES-012 says of one missed.
- Tests that quit an engine during a held setup and open it again.

## Notes
Commit 16c037a fixed the same for a turn that was already running.
