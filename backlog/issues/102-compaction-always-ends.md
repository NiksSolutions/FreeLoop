---
title: Compaction always ends (1.0.1)
status: open
type: afk
blockedBy: []
prd: fixes-after-the-1-0-review
---

## What
Compacting a session of the built-in agent finishes or fails with a message; it never spins. When shortening tool results cannot fit the history into the summary's budget, the oldest messages are left out, with a note saying how many, and Stop works throughout.

## Acceptance
- A history whose text and tool inputs alone exceed the budget, with one tool result over 1000 characters, comes back from the fit step within a bound and fits the budget.
- A result already cut is not picked again; a pass that changes nothing ends the loop.
- Messages are dropped oldest first, a tool call together with its result, and a note at the top says how many were left out.
- A single message larger than the budget has its text cut as a tool result's is.
- A cancelled context ends the fit step.

## Notes
- `fitForSummary` in `internal/harness/builtin/compact.go`. No test covers it today. HRN-013.
