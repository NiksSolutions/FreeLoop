---
title: A check from the project's files waits for approval
status: done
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

## Done
- A file of its own, `.freeloop/check.yaml` (`command`, `rounds`, `minutes`), so that a change to the worktree scripts does not hold the check back. DEVELOPING.md has its format; SET-002 lists it.
- Approved as worktree scripts are, on a mark of its own (`config.ProjectCheckFingerprint`). The rounds and the time limit are part of what is approved, since each round costs.
- The trust prompt lists the command, and the rounds and minutes when the file sets them; what is trusted is only what was shown (`TrustDigest`).
- A file with a mistake in it, an unknown key or a value out of range, applies in nothing. A check set in the app still runs then, and while the project's waits.
- The session says once that the project's check waits or cannot be read, at the end of its first turn, since a session without a result could be taken for one whose work was checked.
- `checkfile_test.go`. The file is read from the project's folder: an agent in a worktree cannot bring another check with its branch.
