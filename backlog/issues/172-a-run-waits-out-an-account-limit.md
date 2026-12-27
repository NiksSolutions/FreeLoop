---
title: A run waits out an account limit reached in the middle of an issue
status: done
type: afk
blockedBy: []
---

## What
From the review of 2026-12-26, at aad89d6 (WFL-005, WFL-007, SES-025), reproduced with a test.
- **An account limit reached while an issue is being worked on stops the run** (`followIssue` and `finishIssue` in `internal/engine/afk.go`). A limit that holds before an issue starts is waited for, since the queue keeps the task (`agentsAtLimit` in `queue.go`). In the middle of an issue the session's turn ends, the issue's file does not say done, and the run stops: "001-store's session ended without marking it done; see the session for more.", or "The session for 001-store failed: see the session" when the agent ends the turn in an error. Neither names the limit, though the session's own banner says "5-hour limit reached; it resets Sat 13:26".
- **A failed check is not sent back while a limit holds** (`roundHeld` in `turncheck.go`), for a window of hours already at its warning. The issue then fails and the run stops.
- **A review that reaches the limit counts as given** (`followReview` in `afk.go`; by reading, not tried): the issue goes to QA as reviewed, or with "Its review failed" when the turn ended in an error.

So a run started in the evening ends at the first limit. It should wait for the reset and go on in the same session.

## Acceptance
- An issue whose session stopped at a limit of its agent stays in progress. The run and its card say which limit holds it and until when, as they do for an issue that has not started.
- After the reset the same session gets one message, shown as the app's own, to go on with the issue. Then its check, its review and the next issue follow as usual.
- The same holds for a review, for a merge session, and for a round of the check that a limit held back.
- What is waited for is saved with the run: a restart of the app neither forgets it nor sends the message twice.
- Refused again after the reset, it waits for the new reset. Refused with no reset to come, the run stops and its reason names the limit.
- A run stopped or paused while it waits sends nothing. A reached budget stops it as today.
- A turn that ended for any other reason stops the run as today, with the same words.
- In a run of several issues at once, each session waits for its own agent's limit and the others go on.
- `make check-app` has a run that reaches a limit and goes on after it. The help's page on workflows says that a run waits, in English, German and Dutch. WFL-005 and WFL-007 in REQUIREMENTS.md say it too.

## Notes
- The queue's task is done or failed by then, so the step has to follow the session itself.
- Wait as the queue does, until the limit's reset however far away: a weekly one can take days, and the card says so.
- Only Claude Code reports its limits today (`internal/harness/acp/limits.go`), so a run on another agent still stops.
- The message is the app's, as a failed check's is (`queued.via`), so that a handover does not take it for the user's last request (`lastRequest` in `stuck.go`).
- `CheckQuit` counts sessions at work, so quitting while a run only waits asks nothing. It should.
- The demo provider needs a line that reaches a limit which resets after a few seconds.

## Done
Built 2026-12-27 (`internal/engine/limitwait.go`). The session's task goes back on the queue with the session it has, so the queue's rules hold for it as before its start. That a session stopped at a limit is read from its transcript, not kept anywhere else.
- A session that waits this way is no longer in error and not in Needs attention, since nobody has to do anything; once the run is stopped it is there again, with the offer to continue on another profile.
- Quitting asks when a run only waits, and says that it goes on when the app is opened again.
- Not tried with a real account at its limit: Claude Code's refusal was read in its adapter at the pinned version and played back in the tests.
- A profile set to continue on another one at its limit still leaves the run behind (issue 173), and nothing keeps the computer awake for the wait (issue 175).
