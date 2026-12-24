---
title: The run's dialog offers a check
status: open
type: afk
blockedBy: [167-an-issue-is-done-when-its-check-passes]
prd: check-at-the-end
---

## What
The AFK dialog says which check the run will use. For a project without one it offers the commands it finds, such as `make test`, and the one chosen becomes the project's check.

## Acceptance
- With a check set, the dialog shows its command and the number of rounds.
- Without one, it offers the project's commands and none is chosen; choosing one saves it as the project's check in the app.
- Going on without a check starts the run as today, and the dialog says that done is then the agent's word.
- A project's own check waiting for approval is named as a problem before the start.

## Notes
- PRD decision 9.
- What the dialog finds today are rule patterns, such as `go test *`. A check needs a command that runs, such as `go test ./...`.
- Words in English, German and Dutch.
