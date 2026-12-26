---
title: A run goes on after the app was closed
status: open
type: human
blockedBy: [172-a-run-waits-out-an-account-limit]
---

## What
From the review of 2026-12-26, at aad89d6 (WFL-005, NFR-REL-001), reproduced with a test.
- **Closing the app ends its runs.** Opened again, the run has stopped with "001-store's session was stopped before it marked the issue done; see the session for more." A crash, a restart of the computer and an update in place (SET-008) end it the same way.
- **A review that was cut off counts as answered** (`followReview` in `internal/engine/afk.go`). The issue waits for QA with no note, though nobody reviewed it.

The rest of a run comes back already: a task that had not started starts, a check that was cut off runs again, and a merge session that was cut off is made again once (`cutOff` in `afkparallel.go`).

## Acceptance
- An issue whose session was cut off by the app's end is in progress again at the next start, and the same session gets one message, shown as the app's own, to go on with it.
- This happens at most three times an issue. Then the run stops and says why, so that a session which brings the app down does not do so for ever.
- A review that was cut off is made again. One cut off a second time leaves a note that the issue was not reviewed.
- A turn the user stopped still stops the run, also when the app is closed right after. A paused run is still paused.
- The question at quitting (GUI-027) and the update in place say that the run goes on at the next start.
- Tests with the app closed and with the app killed: in an issue, in a review, in a merge and while the run waits for a limit. WFL-005 and WFL-007 in REQUIREMENTS.md and the help say what holds.

## Notes
- For a person only because of OQ-070, which asks whether the run goes on by itself. With that decided, set `type: afk`.
- The app's end and the user's Stop are both recorded as a turn `cancelled`, so the transcript does not tell them apart. `turn_ended` needs a mark, written when the engine closes and by `recover` in `runtime.go`; add it to `schemas/events.json`.
- An external agent loads its session again, or starts anew with a recap where it cannot (SES-003), so one message is enough.
- A run of several issues at once can have several sessions to go on with.
