---
title: A check from the project's files waits for approval
status: open
type: afk
blockedBy: [163-a-check-runs-when-a-turn-ends]
prd: check-at-the-end
---

## What
A trusted project can bring its check in `.freeloop/`, so everyone who works on it has the same. It runs only as the user approved it.

## Acceptance
- A trusted project's check runs as it was when the user trusted the project.
- An untrusted project runs none.
- A check that changed since, by a pull, a branch switch or anything else, does not run until approved in Settings; the session says so.
- The trust prompt lists the check's command.
- A check set in the app wins over the project's, field by field.
- A file with an unknown field is refused with its reason, and no check runs.

## Notes
- PRD decisions 7 and 9.
- As a project's worktree scripts are approved (SES-016, SEC-006); use the same mark and the same place in Settings.
- Whether it is a file of its own or part of one that exists is to be settled here; write it into DEVELOPING.md and SET-002's list.
- SECURITY.md: a row or a line for a command that comes from a repository.
