---
title: A deleted session's spend stays in budgets (1.0.2)
status: done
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

## Done, 2026-12-06
- The `usage` table has `profile_id` and `harness_id`, written by the indexing pass from the session's row; `UsageRowsSince` returns the row's own, so the filters in `budgets.go` and `subscriptions.go` needed no change. A session's profile and agent never change (switching profile goes on in a new session, HRN-012), so the row's key stays day, session, provider and model, and a switched session's parts are counted per session. The handoff's summary is recorded in the new session, so the new profile pays for it.
- Not a numbered migration: the two columns are `addedColumns`, as the others an earlier build can live with, so 1.0.1 still opens the database. `attributeUsage` fills every row without an agent from its session each time the database opens, which also covers rows an earlier build writes after going back. A rebuild from the transcripts fills them through the session row it rebuilds from `meta.json`.
- Rows of sessions deleted before this build opened the database stay unattributed: they count in a budget for every session, in no profile's budget and no subscription. The 1.0.2 notes (issue 123) are to say so.
- The Usage page now groups a deleted session's tokens under its agent rather than its provider. The graphs of recent hours (`usage_recent`, GUI-023) still take the agent from the session and lose it on delete; not changed here.
- Checked: store tests for a deleted session's row, the fill of earlier rows (and of a later row an earlier build writes), and a rebuilt database; engine tests for a reached profile budget and the queue after the delete, a subscription's month after the delete, and a switch from one profile to another with either session deleted. `make check-app` was not run for this change.
