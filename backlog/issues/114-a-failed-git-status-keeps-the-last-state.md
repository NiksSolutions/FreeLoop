---
title: A failed git status keeps the last state (1.0.2)
status: open
type: afk
blockedBy: []
prd: fixes-after-the-1-0-review
---

## What
When `git status` fails or times out, the session keeps its last git state: no "not a repository" is written, the branch stays, and commits made meanwhile are attributed on the next good read.

## Acceptance
- A failing git writes no `git_state` and leaves the row's branch.
- Commits made across a failed read appear in the next `git_state`'s commits.
- A Diff-tab commit whose follow-up read fails is still recorded on the next good read.

## Notes
- `gitState`, `refreshGit`, `committed` in `internal/engine`. GUI-051.
