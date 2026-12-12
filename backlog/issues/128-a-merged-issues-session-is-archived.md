---
title: A merged issue's session is archived
status: done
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

## Done
- The step keeps that it was archived (`archived`), so it is done once, on the tick the issue reaches the run's branch and before the run may end on its last issue; a failure to archive is tried again on the next tick while the run goes on.
- The review goes with the issue's session as its subagent, as archiving a session does. A merge session is not the issue's and stays.
- The project's archive script (SES-016) runs for each archived session, as for any.
- No change in the window: it opens a session by its ID whatever its status. That the Board's panel and the QA entry open an archived session was not clicked through in the app; the engine test reads the archived session's events and the QA entry's review answer. Issue 132's app check is where it is seen.
- The uncommitted-worktree case is tested on `archiveMerged` with made-up steps: a run's own sessions leave nothing uncommitted, since the run commits what they left before the review.
