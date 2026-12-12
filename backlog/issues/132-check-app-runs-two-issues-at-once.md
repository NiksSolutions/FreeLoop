---
title: The app check runs two issues at once
status: done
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

## Done
- The step is "a run works on two issues at once and merges them", after the Board's rows step, on the check's other project (pile), which gained two open issues that do not depend on each other; that row now reads "2 open".
- The Board looks every five seconds and the demo's issues and merge take about two, so nothing on the way could be caught by watching. Both moments wait for the user instead: each issue has the demo's agent ask before it starts, so both cards wait in Working together, and the scripted provider's merge session asks too for such an issue, so the card waits in In review as "Merging into the run" with the request on it. That also shows a merge session's request on the card in the real app (issue 126).
- Under the sandbox the dialog says `git merge *` is already allowed, so the check takes ticked or already allowed.
- What git has afterwards (both commits on the run's branch, the issues' worktrees gone, their branches kept) is checked by `scripts/appcheck.sh` after the pass, as the page cannot run git.
- Both issues are QA'd at the step's end, so nothing of the run is left in Needs attention for the steps after it.
