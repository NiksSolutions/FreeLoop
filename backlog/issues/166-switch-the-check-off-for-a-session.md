---
title: The check can be switched off for a session
status: done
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

## Done
- `check_changed` records the choice and `sessions.check_off` holds it; `foldEvents` reads it back when the index is rebuilt from the transcripts.
- A fork takes over the choice as the source has it now, also when it starts before the switch, and so does a session continued on another profile.
- Switched off while the check runs, a failure is shown and not sent back: no further round begins.
- `SessionCheck.tsx` in the Settings tab's Tools group. A project without a check, an untrusted one and a helper's session show nothing.
- The conversation says when the check is switched off and on, and the Markdown export too.
