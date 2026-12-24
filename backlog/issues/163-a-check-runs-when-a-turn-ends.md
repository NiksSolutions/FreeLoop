---
title: A project's check runs when a turn ends
status: open
type: afk
blockedBy: []
prd: check-at-the-end
---

## What
A project can have a check, set in the app. When an agent's turn ends and files changed in it, Freeloop runs the check in the session's environment and the conversation says whether it passed. A failure is only shown; nothing goes back to the agent yet.

## Acceptance
- A turn that changed a file runs the check once, after the agent has ended; exit 0 is passed, any other code is failed.
- A file changed by a shell command that reported no edit counts as changed.
- A turn that changed nothing, was cancelled or ended in an error runs no check; nor does a project without one.
- A check still running after 10 minutes is stopped with its processes and shown as out of time; one that cannot start is shown with its reason.
- Stop during the check stops it, and the conversation says so.
- While the check runs the session counts as working: a message sent then is queued, and a queue task is not done.
- The result is an event of its own with the command, the outcome, the exit code, how long it took and the end of the output, valid against the schema; a replay shows what the live session showed.
- Known secrets are removed from the recorded output.
- The engine test passes for the built-in agent and for the reference ACP agent.

## Notes
- PRD decisions 1, 5, 6, 8, 10 and 13.
- Requirement ID: HRN-024, the next free one. Write it into REQUIREMENTS.md in this issue, since the commits name it.
- The engine's turn loop is the place: it holds the session busy, so whatever asks whether a turn runs sees the check too. The harness has already recorded `turn_ended` by then, so look at what reacts to that event, such as the notification that a session finished, and decide for each whether it waits.
- A checkpoint honours the project's .gitignore and leaves out nested repositories, `.claude/` and `.freeloop/`, and can be off for a session. Without one, fall back on `changedFilesSince`, which reads the tool calls.
- The app's setting sits beside the project's worktree scripts. A project's own file is issue 165.
- A new event type: follow DEVELOPING.md's steps for one. Words in English, German and Dutch.
