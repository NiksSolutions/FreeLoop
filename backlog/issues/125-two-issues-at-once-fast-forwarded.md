---
title: A run works on two issues at once and fast-forwards what it can
status: done
type: afk
blockedBy: []
prd: parallel-afk-runs
---

## What
The AFK start dialog has "Issues at once", 1 by default and up to the queue's limit. At 1 the run is today's. From 2 the run makes its own branch and worktree first, starts every unblocked AFK issue (up to the number, and the room the queue has) in a fresh worktree branched from the run's branch, and, when an issue is done and its review has answered, moves the run's branch forward to it if the run's branch has not moved since. Only then is the issue "Ready for your QA" and may the issues it blocked start. A branch that cannot be fast-forwarded stops the run with a reason that names the branch, which stays; the merge session comes with issue 126.

## Acceptance
- At 1, the serial run's tests pass unchanged: one shared worktree, no run worktree made up front.
- At 2, two independent issues are working at the same time, each session in its own worktree on its own branch.
- The run's own worktree exists, with the project's setup run in it, before the first issue's session starts.
- The first issue to be done and reviewed is fast-forwarded into the run's branch with no session started for it, and is then listed as ready for QA.
- An issue blocked by another starts only after its blocker is in the run's branch, and its worktree has the blocker's change.
- An issue whose review has not answered is not merged.
- A reviewed issue whose branch cannot be fast-forwarded stops the run with the reason and keeps its branch, worktree and session.
- The number in the dialog is refused below 1 and above the queue's limit, in the dialog and by the engine.
- The cap counts issues started; with a cap of 3 and 2 at once, a third starts and a fourth does not.

## Notes
- PRD decisions 1 to 5, 8 and 10. Done is read from the issue file's status in the issue's own worktree; the next issues are picked from the backlog as the run's branch has it.
- The run's record keeps the number and, per step, the issue's branch and worktree; `Steps` is already a list. Today the run's worktree is its first session's (`Anchor`); a parallel run's is the run's own.
- Engine tests with the scripted provider and real git in a scratch repository, through `PrepareAFK`, `StartAFK` and the tick. Frontend test for the dialog's number.
- Everything through the environment layer (ENV-001). The dialog's words in English, German and Dutch.
- Documents in the same commit: WFL-007 in REQUIREMENTS.md "as built" so far, ROADMAP.md's item 6, and OQ-042 amended as the PRD's decision 14 says, dated 2026-12-11.

## Done
- The run's own worktree is held by a session of the run's ("AFK run: <project>") that sends no prompt: the project's setup runs for it as for any worktree session, and the run's branch is merged from its Diff tab after QA. Issue 126's merge sessions can share its worktree as a review shares an issue's.
- An issue counts towards "Issues at once" from its start until it is in the run's branch, so a reviewed issue waiting to merge holds a place.
- The engine takes 0 as "not given" (one at a time, as a schedule or `/afk` starts it) and refuses a number below 0 or above the queue's limit; the dialog refuses 0 too.
- Until issue 127, a run that stops marks the other issues in progress as stopped at; sessions already working go on unfollowed, and tasks not started leave the queue.
- "Issues at once" is after the pickers in the dialog, so the profile is still its first control (the app check's focus step).
- A file the setup writes into the run's worktree and an issue commits would make the fast-forward fail on an untracked file in the way; the run then stops with git's message. Not handled further here.
- The help page still says one issue at a time, which holds at the default; it should say more once issue 126 makes a run of several useful.
