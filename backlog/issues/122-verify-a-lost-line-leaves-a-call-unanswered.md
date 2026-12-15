---
title: "Verify first: a lost transcript line leaving a tool call unanswered"
status: done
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

## 2026-12-07
- It did, both ways. `Restore` fills a lost line with a note in the role that keeps turns alternating, and `repair` answered only a call in the history's last message, a crash's. A lost result left the call before it with no result, and a lost call left the result after it answering nothing; Anthropic's and OpenAI's APIs refuse either, so every later request of the session failed. `repair` now first pairs the whole history (`pairCalls` in `internal/harness/builtin/builtin.go`): a call with no result in the next message gets one saying its result was lost and it may or may not have run, first in that message as results go, and a result whose call was lost becomes text that keeps what it said. It is done in memory on every restore; the saved record is not changed. The count of lost messages the session notes is taken before, from `Restore`'s history, so it is unchanged. `TestARestoredGapKeepsCallsAndResultsPaired` restores a transcript with a result's line removed and one with a call's line removed, sends a prompt and checks every call in what the provider got has a result after it and every result a call before it; both failed before.
