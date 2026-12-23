---
title: "A schedule moved to another project keeps the old one's allowed commands"
status: open
type: afk
blockedBy: []
---

## What
From the review of 2026-12-23, at 5d890ad (SES-012, WFL-006), reproduced with a failing test.
- **Changing a schedule's project keeps the commands allowed for the old one, and does not show them** (`frontend/src/Schedules.tsx`): the run then allows commands the user no longer sees, or cannot start (`internal/engine/afk.go`).

## Acceptance
- Changing the project takes the allowed commands from the new one and shows them before saving. What the schedule holds is always what the form shows.
- The engine refuses a schedule whose commands are not its project's, with a reason.
- Tests for both.
