---
title: An AFK run works on several issues at once (WFL-007)
status: open
---

## Problem

An AFK run does one issue at a time (WFL-005): its sessions share one worktree, and the next issue is queued only when the last is done and reviewed. A backlog of ten issues where six do not depend on each other still takes ten issues' time, while the queue's other slots and the agent's allowance sit unused. The user who slices a PRD in the evening finds half of it done in the morning.

The single worktree is also what makes dependencies work today: an issue blocked by another starts on top of the other's commits because both worked in the same place. Giving each issue its own worktree takes that away, so a parallel run has to say when the issues' work comes together and what a newly unblocked issue starts from.

## Solution

The start dialog gains "Issues at once", 1 by default and up to the queue's limit. At 1 the run is today's, unchanged. From 2:

- The run makes its own branch and worktree first. Every unblocked AFK issue, up to the number chosen and the room the queue has, starts as a session in a fresh worktree branched from the run's branch as it then stands.
- When an issue is done and its review has answered, its branch goes into the run's branch, one issue at a time. If the run's branch has not moved since the issue branched off, the app moves it forward by itself. Otherwise a merge session merges the branch, resolves what conflicts, runs the tests and commits.
- Once merged, the issue is "Ready for your QA", the issues it blocked may start, and its session is archived, which removes its worktree and keeps its branch.
- On the Board, Working holds several cards. A reviewed issue stays in In review with "Waiting to merge", then "Merging into the run", until it is merged.
- When an issue or a merge fails, or a budget is reached, the run starts nothing new, lets the work in flight finish and merge, and then stops with the reason. What was not merged stays as it is for the user to merge from the Diff tab.

The run's branch is still the one branch that holds the finished work, which the user QAs and merges after QA (OQ-040).

## User stories

- As someone with a sliced backlog, I want the issues that do not depend on each other worked on at the same time, so that a night's run finishes more of it.
- As someone whose issues depend on each other, I want a blocked issue to start from its blocker's merged work, so that a parallel run is as correct as a serial one.
- As the one who QAs, I want one branch with every finished issue in it, tested after each merge, so that I check the work in one place.
- As someone paying for the run, I want no agent spent on a merge that needs none, and the merges' cost shown with the run's, so that I see what running in parallel cost.
- As someone who comes back to a failed run, I want the finished work merged and the rest left untouched, so that nothing paid for is lost and nothing unseen was built on.
- As someone with scheduled runs, I want them to behave as before until I choose otherwise.

## Decisions

1. **"Issues at once" in the start dialog, default 1, up to the queue's limit; a workflow file may set its default.** At 1 the run is the serial run, in one shared worktree with no merges. Always running in parallel would make every run pay for a worktree's setup per issue (SES-016) and for merge sessions, also for a backlog that is a straight chain, and would replace a path tried on real projects with one that is not. The queue's limit still caps the total, so other queued tasks leave a run fewer slots.
2. **The run makes its own branch and worktree at the start and runs the project's setup there; each issue gets a fresh worktree from the run's branch as it then stands.** Merge sessions run the tests in the run's worktree, so it must exist and be set up before any issue ends.
3. **Each issue is merged into the run's branch as it finishes its review, one merge at a time, in the order the reviews finish.** Merging in waves leaves a slot idle until the wave's slowest issue ends; merging only at the end gives a blocked issue nothing to start from. Merging per issue also shows a conflict early and small. Issues running side by side do not depend on each other, so no other order is needed.
4. **An issue unblocks others only once it is merged.** The run picks its next issues from the backlog as the run's branch has it.
5. **The engine fast-forwards the run's branch when it can; every other merge is a merge session's.** A fast-forward's tree is exactly the one the issue's session tested and the review read, so an agent adds nothing. Any other tree is new, and later issues branch from it unattended, so an agent runs the tests on it. The engine merging whatever git accepts was not chosen: a merge git accepts and the tests do not would go unseen.
6. **A merge session runs as an issue's session:** the run's AFK profile, the issues' model and effort, the run's mode, environment and rules, in the run's worktree. `git merge` is listed in the start dialog with the other commands to allow up front, with what the policy says of it; anything else it wants waits in the attention view (SEC-003). Resolving a conflict is the same kind of work as the issue. A role of its own in model sets was not chosen: a setting in every set for a choice few would make differently.
7. **The run counts a merge from git, not from the agent:** the issue's branch is contained in the run's branch, no merge is in progress and nothing is uncommitted in the run's worktree. A merge session that ends without that is a failed merge. The same for every harness (HRN-001), as done is read from the issue's file.
8. **The review reads the issue's own worktree before the merge, and gates nothing, as today.** Done is read from the issue file's status in that worktree.
9. **After a failed issue, a failed merge or a reached budget the run winds down:** nothing new starts, issues in flight finish, are reviewed and merged, then the run stops with the reason. Cancelling the others would throw away work that is paid for and probably fine; carrying on with unrelated issues stays not planned (ROADMAP, Workflows, "Not in"). Unmerged branches stay for the user to merge from the Diff tab.
10. **Stop cancels everything at once; Pause starts nothing new and lets work in flight go on; the cap counts issues started.** As in a serial run.
11. **A merged issue's session is archived,** which removes its worktree and keeps its branch, through the existing path. After the merge the worktree holds nothing the run's branch lacks and is stale from then on; a fix after QA belongs in the run's worktree. The branch is kept since it shows what the issue alone changed. A failed or unmerged issue keeps its session, worktree and branch. The Board's card and the QA entry still open an archived session.
12. **Merging shows inside In review:** "Waiting to merge" while another merge is ahead, then "Merging into the run"; "Ready for your QA" only once merged, since QA is on the run's branch. No fifth column: a merge is seconds or a short session. A merge session that asks for something gives the card the existing "Waiting for you" mark.
13. **Merging is two more states of the issue's step in the run's record, not a step of its own.** The run view keeps one line per issue, with the merge session linked beside the issue's session and its review, and the merge sessions' cost counts in the run's cost with the issues' work (WFL-015).
14. **OQ-042 is amended.** It was closed (2026-11-08) as one merge session per run, merging in dependency order. Decisions 3 and 5 make it a merge per issue, with the engine fast-forwarding by itself; the user agreed to both on 2026-12-11. What stays of it: an agent, not the app, does every merge that could conflict, and where it stops the user merges the rest from the Diff tab.

## How it is tested

- **Engine, with the scripted provider and real git in a scratch repository, through the run's public calls (prepare, start, pause, stop, the tick):**
  - two independent issues work at the same time, each in its own worktree;
  - the first to finish is fast-forwarded with no session, and the second gets a merge session;
  - an issue blocked by another starts only after its blocker is merged, from the run's branch, and its worktree has the blocker's change;
  - a conflict is resolved by the merge session and counted from git;
  - a merge session that ends without merging winds the run down and leaves the issue's branch and worktree;
  - a failed issue lets its neighbour finish and merge, then the run stops with the reason;
  - a reached budget winds the run down;
  - Stop cancels every session of the run, and Pause starts nothing new;
  - a merged issue's session is archived, its worktree gone and its branch kept;
  - an app stopped during a merge goes on from what git says, with one merge session at most;
  - `git merge` reaches the sessions as a session rule only when allowed in the start dialog;
  - at 1, the serial run's tests pass unchanged.
- **Frontend, `node --test`:** an issue's column and mark for the two new states, and the start dialog's number and its bounds.
- **`make check-app`:** a run at 2 on the demo provider, from the start dialog to two issues ready for QA on one run branch.
- **People:** a run at 2 or more on a real project with a real model. Recorded in the roadmap as not tried until done; the default stays 1 at least until then.

## Out of scope

- A run continuing past a failed issue.
- A model-set role for merges; they use the issues' model.
- The review's findings sent back to an issue's session without the user.
- Merging the run's branch into the user's checkout: the user's, from the Diff tab after QA.
- Reusing worktrees between issues to save setup time.
- A warning when two sessions edit the same files, and bringing a worktree up to date with the main branch: features of their own.
- Runs in parallel across projects: one run per project at a time, as now.
- Several GitHub issues at once from the issue picker (SES-025's open item).

## Open questions

- **Does Linux's sandbox let a session merge in the run's worktree?** The Mac's does (issue 126, `TestParallelRunMergesInTheSandbox`): the merge session, confined to the run's worktree, merges as an issue's session commits in its own. Under bubblewrap it was not tried; the places written are the same as for a commit there.
