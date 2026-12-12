---
title: A workflow file sets how many issues at once
status: done
type: afk
blockedBy: [125-two-issues-at-once-fast-forwarded]
prd: parallel-afk-runs
---

## What
A workflow file may name how many issues its AFK run works on at once. The start dialog opens with that number, a run started without the dialog (a schedule, `/afk`) uses it, and the built-in workflow says 1.

## Acceptance
- A workflow with the setting at 2 opens the dialog at 2, and a scheduled run of it works on two issues at once.
- A number above the queue's limit is brought down to the limit, and the dialog says so.
- A workflow without the setting, and one from before it existed, gives 1.
- A value below 1 or not a number fails the workflow's validation with its line.
- The setting is part of the workflow's fingerprint, so a changed file waits for approval as other changes do.

## Notes
- PRD decision 1. The Workflows page shows the number with the workflow's other AFK settings. Update WFL-001's format in the documents.

## Done
- The setting is `afk.atOnce`. It is left out of a workflow's fingerprint when the file has none, so files approved before keep their approval; with a number it is part of what is approved.
- Left out is one at a time; `atOnce: 0` is refused, as a negative number is, and a word fails with the file's line.
- A run started with no number takes the workflow's, which is how a schedule and `/afk` start one (`schedules.go` passes none). The test starts such a run directly; it does not wait for a schedule to fire.
- The plan carries the workflow's number beside the one it opens with, so the dialog can say when the queue's limit brought it down. That note and the Workflows page's "up to N at a time" have no test of their own beyond the type check.
