---
title: The Board prices a run without re-reading transcripts (1.0.2)
status: open
type: afk
blockedBy: []
prd: fixes-after-the-1-0-review
---

## What
The Board and an issue's detail show what a run cost without reading whole transcripts on each poll.

## Acceptance
- A run's and an issue's cost come from the usage index by session, and equal what the transcript fold gave.
- The small-reads test (NFR-PERF-002) covers `Backlogs`, `Backlog` and `IssueDetail`.

## Notes
- `runCost` / `sessionCost` in `internal/engine/runcost.go`, called from `backlog.go`. WFL-015.
