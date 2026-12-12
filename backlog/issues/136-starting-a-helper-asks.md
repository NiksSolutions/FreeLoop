---
title: Starting a helper asks through the broker
status: open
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
