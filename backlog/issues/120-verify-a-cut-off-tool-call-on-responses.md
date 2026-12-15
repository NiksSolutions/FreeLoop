---
title: "Verify first: a cut-off tool call on the Responses adapter"
status: done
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

## 2026-12-07
- It did. `fromResponse` (`internal/provider/openairesponses`) put `{}` in place of a function call's arguments that were not JSON, so a call cut off at the output limit (`response.incomplete`, `max_output_tokens`) reached the loop as a valid call with no arguments, past the cut-off guard in `builtin.go`, and ran: a `write_file` with no path or content, a `list_dir` of the project's root. Now a call keeps the arguments it got, and only one with none at all gets `{}`, as the Chat Completions adapter already did; the loop refuses the cut-off one ("the tool input is not valid JSON (it may have been cut off)", `builtin_test.go`'s cut-off test) and puts `{}` in its place when the history is sent again (`sanitize`). `TestACutOffCallKeepsItsArguments` streams a stand-in `response.incomplete` with one call cut off mid-arguments and one with none; it failed with `{}` before.
