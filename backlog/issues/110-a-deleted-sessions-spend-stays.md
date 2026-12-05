---
title: A deleted session's spend stays in budgets (1.0.2)
status: open
type: afk
blockedBy: []
prd: fixes-after-the-1-0-review
---

## What
Deleting a session does not lower what its profile's budget or its subscription counts. A session handed to another profile charges each profile its own part.

## Acceptance
- Each usage row stores the profile and the agent active when it was written.
- A migration fills existing rows from sessions that still exist; a rebuild from transcripts fills the same columns.
- Reach a profile's budget, delete the session: the budget still holds and the queue stays held.
- A subscription's month keeps a deleted session's value.
- A session switched from profile A to B counts each profile's usage under its own budget.

## Notes
- `UsageRowsSince` in `internal/store`, the filters in `engine/budgets.go` and `subscriptions.go`. Rows of sessions already deleted stay unattributed; the release notes say so.
