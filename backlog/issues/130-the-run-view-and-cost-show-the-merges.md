---
title: The run view and the run's cost show the merges
status: done
type: afk
blockedBy: [126-a-merge-session-for-what-cannot-be-fast-forwarded]
prd: parallel-afk-runs
---

## What
The run view keeps one line per issue and links its merge session beside the issue's session and its review; an issue that was fast-forwarded says so. The merge sessions' cost counts in the run's cost with the issues' work, and the run view says how much of it the merges were.

## Acceptance
- A merged issue's line links its session, its review and its merge session; a fast-forwarded one has no merge session and says it was fast-forwarded.
- The run's cost includes each merge session's priced usage, under the issues' work (WFL-015).
- The part that was merging is shown on its own, and is nothing for a serial run.
- The Board's panel for an issue lists the merge session among the sessions that worked on it.
- Frontend tests for the line and the cost's parts; an engine test for the cost with one merge session.

## Notes
- PRD decision 13. The words in English, German and Dutch. Update WFL-015's "as built".

## Done
- Merges is a part of Issues, said after it ("of which merging"), and not added to the total again. A merge session cut off before the one that merged counts too: the step now keeps it (`mergeBefore`), where issue 129's retry had dropped it.
- The Usage page's grouping by run and the cost of a commit count a merge session as its run's and its issue's (`runSessions`).
- The pull request's cost line is as it was: Issues has the merges in it, not told apart.
- The run view links the merge session that merged or is merging; one cut off before it is in the Board's panel, not in the run view.
- `make check-app` passed on the third run. The first two each failed one check that drives the real window by time, a different one each time and neither in what this issue changed: "the terminal says what it is and counts wide characters" timed out waiting for the shell (and the scenario then ran out of time), and the phone pass's "the keyboard opening keeps it in view". Neither failed in the six runs before; if they fail again they want looking at on their own.
