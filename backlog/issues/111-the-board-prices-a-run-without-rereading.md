---
title: The Board prices a run without re-reading transcripts (1.0.2)
status: done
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

## 2026-12-06
- Done. A run's Issues and Reviews, each issue's cost and the issue's panel come from the usage per day and session: `Store.SessionsUsage`, one query per run over a new index `usage_session` on `usage (session_id)`, made outside the migrations so 1.0.1 still opens the database. The rows are priced by the same `priceCalls`, models in the order of their first calls. No transcript is read for them.
- Planning stops at the moment the run began, and the index counts by day, so it cannot be cut afterwards. `StartAFK` keeps the planning session's rows as the run begins, in the run's record: `planningUsage` in `afkruns.json` (`AFKRun.PlanningUsage []config.DayUsage`, omitted when nil, `[]` when nothing was spent). `Store.SessionUsageNow` takes them under the transcript's append lock after catching the session's index up to its transcript, and the moment it read them is the run's `StartedAt`, so they hold every call before the start and none after. `LoadAFKRuns` decodes with `json.Unmarshal` without `DisallowUnknownFields`, unchanged since 1.0.1, so an older build ignores the field; if it rewrites the file the field is lost and that run falls back as below.
- A run recorded before this change, or whose planning could not be read as it began, has no rows: its planning is still read from the session's transcript up to `StartedAt` the first time the app is asked about it, then kept in memory (`Engine.planned`). For such a run the first Board poll after launch reads its planning session once; a newer run's polls read none.
- Where the figure differs from the transcripts: a deleted session's spend stays in the run, the planning session's too, as in budgets since issue 110 and as the Usage page's grouping by run already counted it; the transcripts lost it. A failed read of the index shows the part as unpriced, not $0. The index is as current as the Usage page's, so an issue or review session whose index is behind its transcript (just after launch, before the catch-up) counts less until caught up. Calls that named no model before a first model change count under the session's model then in a live index, and under the first named model in the transcripts (`FromStart`).
- Checked: `TestRunCostFromUsagePerDayIsTheTranscripts` gives exactly the transcripts' run, parts and issue cost, Planning included, with its session spending before and after the start on the same day. It covers two days with a price change, several models, a call naming none, cache reads and writes with an hour's, a long prompt, an adjustment, a turn total, an unreported turn, an unpriced model and a fork; a run without kept rows gives the same Planning; deleting a review's session and the planning session leaves the run's cost as it was. `TestRunCostPlanningOfAnEarlierRun` is the fallback, read once; `TestRunCost` sees `StartAFK` keep the rows; `TestSessionsUsage` and `TestSessionUsageNowCatchesUp` (which fails without the catch-up) in the store; `TestAFKRunsKeepPlanningUsage` in config, for the field's nil and empty through the file. `TestSmallQuestionsDoNotReadWholeTranscripts` covers `Backlogs`, `Backlog` and `IssueDetail` with no whole transcript read, and failed before the change. `go test -race ./internal/engine/ ./internal/store/` and `make lint` pass; `make check-app` was not run.
