---
title: A failed git status keeps the last state (1.0.2)
status: done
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

## 2026-12-06
- Done. `gitState` (`internal/engine/git.go`) also says whether it read anything. A `git status` that fails or times out, or in an untrusted project one of its plumbing reads, reads nothing, and `refreshGit`, the Diff panel's refresh of a session with no runtime (`gitChanged`) and `committed` then write no `git_state`: the session keeps its last state and its row its branch.
- A failure is told from no repository by `git rev-parse --git-dir`, asked after the failed read: only exit 128, git's exit for a folder in no repository, counts as none. Exit 0 (a repository whose status failed, as with a corrupt index), any other exit, or none at all (git missing, killed, timed out) leaves the state unknown. A folder that stops being a repository still writes one `repo: false` state, as before; so does a `.git` git rejects.
- The next good read lists from the last good HEAD, so commits made meanwhile are in it. A commit the app made (the Diff tab's, an AFK run's) whose own read failed is remembered for its session (`Engine.unrecorded`, in memory), and the next good read, whether the runtime's refresh, the panel's next action or the app's next commit, lists it as the app's (`cause: commit`). `committed` in a running session now lists from what the session last read, so commits made while git could not be read are not skipped when the app's own read is the next good one.
- `TestGitStateTellsAFailureFromNoRepository`, `TestAFailedGitReadKeepsTheLastState` and `TestAnUnreadDiffCommitIsRecordedWithoutARuntime` use a stand-in git on PATH whose status fails or hangs (skipped on Windows; the case with no git at all runs there too). Each failed before the change.
- Left as they were: a remembered commit of the app's is forgotten if the app quits before a good read, and is then listed as a commit the session only saw; a new session whose first read fails starts without a base commit.
