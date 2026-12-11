---
title: The app check runs two issues at once
status: open
type: afk
blockedBy: [126-a-merge-session-for-what-cannot-be-fast-forwarded, 128-a-merged-issues-session-is-archived]
prd: parallel-afk-runs
---

## What
`make check-app` gains a step: on the demo provider, in the real app with its sandbox, a run started from the dialog at 2 takes two independent issues to "Ready for your QA" on one run branch.

## Acceptance
- The step sets "Issues at once" to 2 in the start dialog and starts the run.
- Two cards are in Working at the same time.
- Both end in In review as "Ready for your QA", one after "Merging into the run".
- The run's branch has both issues' commits, and both issues' sessions are archived.
- The existing step for the serial run still passes.
- `make check-app` passes locally as a whole.

## Notes
- The demo provider needs a script for a merge session: `git merge` of the named branch, the tests, a commit.
- A failed check says which checks failed (NFR-REL-003); keep the new checks' names plain.
