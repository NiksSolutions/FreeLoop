---
title: Verify first: a lost transcript line leaving a tool call unanswered
status: open
type: afk
blockedBy: []
prd: fixes-after-the-1-0-review
---

## What
Find out whether a session restored with a tool-result message missing from mid-history sends a tool call with no result, which providers refuse, and repair the whole history on restore if so.

## Acceptance
- A transcript with such a line removed restores to a history every adapter accepts, or the test shows it already does.

## Notes
- `Restore` and `repair()` in `internal/harness/builtin/builtin.go`. Neither release waits for this.
