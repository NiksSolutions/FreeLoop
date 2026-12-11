---
title: A merged issue's session is archived
status: open
type: afk
blockedBy: [125-two-issues-at-once-fast-forwarded]
prd: parallel-afk-runs
---

## What
Once an issue's branch is in the run's branch, its session is archived: its worktree is removed and its branch kept, through the path archiving already takes. The Board's card, the issue's panel and the QA entry still open the session to read. An issue that failed or was not merged keeps its session, worktree and branch.

## Acceptance
- After a fast-forward, the issue's session is archived, its worktree is gone and its branch is still there.
- The same after a merge session's merge (when issue 126 is done; otherwise covered there).
- The issue's review session is archived with it.
- A failed issue's and an unmerged issue's session, worktree and branch are untouched.
- A worktree that holds something uncommitted is not removed, and the step says so.
- The QA entry and the Board's panel open an archived session.
- In a serial run nothing is archived.

## Notes
- PRD decision 11. `removeWorktree` already refuses a worktree with uncommitted changes; the run commits what a session left before the review, so this should be rare.
- The run's own worktree and the merge sessions stay: fixes after QA happen there.
