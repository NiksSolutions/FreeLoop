---
title: The run's dialog offers a check
status: done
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

## Done
- `PrepareAFK` returns the project's check and, while it has none, the commands to choose one from (`checkOffers`): those it finds for the rules, as commands that run. The other check targets of a Makefile, such as `check-app`, are not among them, since what they touch is not known.
- The choice is saved when the run starts (`AFKStart.Check`), so a dialog closed without a start changes nothing. A command that was not offered is refused, and a run never replaces a check the project has.
- A check that waits for approval or has a mistake in it keeps a run from starting, one by a schedule too: each issue would fail for it after its session had done the work.
- `AFKCheck.tsx` in the start dialog, above the commands to allow.
