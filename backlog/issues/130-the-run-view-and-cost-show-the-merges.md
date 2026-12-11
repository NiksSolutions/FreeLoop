---
title: The run view and the run's cost show the merges
status: open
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
