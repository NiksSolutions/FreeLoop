---
title: Starting a helper asks through the broker
status: done
type: afk
blockedBy: [134-a-helper-in-the-background]
prd: helper-sessions
---

## What
Starting a helper is a permission request on the parent's session, made by the engine: a card that says which agent and model the helper would be and what it is told. It can be allowed for the session and by rule.

## Acceptance
- In ask mode a start asks, and the helper is created only once allowed.
- Allowed for the session, a second start does not ask.
- Denied, no helper exists and the agent is told it was denied, with the user's reason when given.
- A deny rule for helpers refuses the start in every mode.
- `task` asks the same way.
- A planning parent's start asks too, and its helper only reads.
- The card shows in the conversation, the panel's Approvals tab and Needs attention like any other.

## Notes
- PRD decisions 3 and 7. One request made by the engine, so it is the same for the external agents of issue 140.
- `task` started without a card until now (HRN-014): change that requirement's text and SECURITY.md's row in the same commit.
- How a rule names a helper start (a tool name of its own, matched by profile) is to be settled here; write it into DEVELOPING.md's rules section.

## Done
- A rule names a helper's start as tool `helper:<profile>` (`permission.HelperToolFor`), kind `other`: `allow helper:codex`, `deny helper:*`. "Allow always" saves the first for the helper's profile. Written into DEVELOPING.md ("Helpers") and SECURITY.md's design rules.
- The request is on the agent's own tool card (`harness.ToolCall(ctx)`), which waits again after its think call was allowed; a start with no tool call behind it (the socket's, issue 140) gets a card of its own. The request's new `detail` says the profile, model and mode the helper would get and what it is told, and the card shows it.
- Plan mode lets a helper's start through to the rules and the user (the broker's `startsHelper`); anything else of kind `other` it still refuses.
- The broker runs a session's hooks before it allows anything, and fails closed for a session whose agent is not running: a test that calls the helper service directly starts the parent's agent first. In the app a parent asking for a helper always has its agent running.
- Settings → Rules has no entry for helpers in its editor; a rule for them is written in `rules.yaml` or saved by "Allow always".
- `make check-app` failed three times in a row on this machine in the terminal step ("timed out waiting for the shell's answer"), on this branch and on `main` alike, and then passed it four times, on both and on `main` with its modules as before 1.0.6's upgrade: something on the machine at the time, not found. The phone pass's "the keyboard opening keeps it in view" failed in each of those later runs, on `main` too, and passed on CI's dry run of 1.0.6.
