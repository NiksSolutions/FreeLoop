---
title: Verify first: a cut-off tool call on the Responses adapter
status: open
type: afk
blockedBy: []
prd: fixes-after-the-1-0-review
---

## What
Find out whether the OpenAI Responses adapter turns a tool call cut off at the output limit into `{}` so that it runs, and keep the raw arguments if so, so the loop's cut-off guard sees them.

## Acceptance
- A recorded or stand-in `response.incomplete` in the middle of a function call is shown to reach the harness as invalid input, or the adapter is changed so it does.

## Notes
- `fromResponse` in `internal/provider/openairesponses`; the guard is in `builtin.go`. Neither release waits for this.
