---
title: A run follows the session that took over at a limit
status: open
type: afk
blockedBy: [172-a-run-waits-out-an-account-limit]
---

## What
From the review of 2026-12-26, at aad89d6 (HRN-020, WFL-005), reproduced with a test.
- **With a profile's `onLimit` set, the run stops while the work goes on without it** (`continueOnLimit` and `HandOff` in `internal/engine/stuck.go`). At a limit the issue's session continues in a new one on the profile named there. The run does not know that session: it stops with "001-store's session ended without marking it done", while "AFK 001-store: Store a draft · Fallback" works on in the run's worktree. Stopping the run does not reach it, its cost is not in the run's, and an issue it marks done is not checked, reviewed or merged.
- **The new session has nothing of the run's** (`SwitchProfile` in `handoff.go`): not its mode, not the commands it allows, not its tags or workflow. So it also stops to ask about what the run may do.

## Acceptance
- An issue whose session continued on another profile stays in progress, and its step follows the new session to done, the check and the review. The card opens the new session.
- The new session has the run's mode, as far as its agent has one like it, the commands the run allows, its tags and its workflow.
- The run's cost has both sessions, and Stop stops the new one.
- A continuation that fails, as when the named profile is gone, waits for the reset instead (172).
- The same for a review and for a merge session.
- The next issues start on the run's own profile and wait for its limit, as the queue has them do.
- An app closed while the new session is being made loses neither it nor the issue.
- Tests for each. HRN-020 and WFL-005 in REQUIREMENTS.md say what holds.

## Notes
- The old session records the new one in `handed_off` (`toSessionId`).
- A model writes the handover first, which takes a while. The run must not judge the old session in the meantime.
- `continueOnLimit` runs when the turn ends, and so does the run's look at the session. Nothing settles today which comes first.
- "Continue with…" chosen by the user records the same event. Say in WFL-005 whether the run follows that too.
