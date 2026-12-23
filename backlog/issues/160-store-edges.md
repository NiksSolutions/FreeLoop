---
title: "A rebuilt index counts a fork twice, and a lost transcript end leaves the index ahead"
status: open
type: afk
blockedBy: []
---

## What
From the review of 2026-12-23, at 5d890ad (SES-002, NFR-REL-001, PRV-007), each reproduced with a failing test.
- **Rebuilding a lost database counts a fork's copied usage again** (`internal/store/recover.go`): `copied_seq` is kept in the row only, which is what was lost.
- **After a transcript lost its last events, new ones are neither searchable nor counted** (`repairRow` in `internal/store/store.go`): `indexed_seq`, `recent_seq` and `activity_seq` stay past the transcript's end, so the next events look handled.

## Acceptance
- A rebuild gives the usage from before the loss, forks included, for transcripts written before this fix as far as they tell.
- A repaired row's marks never pass its transcript's last event, and what is written next is found by search and counted.
- Tests for each.
