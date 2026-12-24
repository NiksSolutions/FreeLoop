---
title: The check can be switched off for a session
status: open
type: afk
blockedBy: [163-a-check-runs-when-a-turn-ends]
prd: check-at-the-end
---

## What
The session's Settings tab shows the project's check, and a switch turns it off and on for this session.

## Acceptance
- A session of a project with a check has it on.
- Switched off, the next turn runs no check; switched on again, the one after does.
- The choice is in the transcript and holds after a restart and in a fork.
- The tab shows the command and where it comes from, and says when a project's check waits for approval.
- A session of a project without a check shows no switch.

## Notes
- PRD decision 14.
- The group is Tools in the session's settings (GUI-055), unless another reads better.
- Words in English, German and Dutch.
