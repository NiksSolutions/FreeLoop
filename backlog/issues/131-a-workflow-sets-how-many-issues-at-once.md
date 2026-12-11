---
title: A workflow file sets how many issues at once
status: open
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
