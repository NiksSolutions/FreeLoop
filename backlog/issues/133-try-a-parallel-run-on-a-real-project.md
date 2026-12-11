---
title: Try a parallel run on a real project
status: open
type: human
blockedBy: [127-a-failure-winds-the-run-down, 129-a-parallel-run-survives-a-restart, 130-the-run-view-and-cost-show-the-merges, 131-a-workflow-sets-how-many-issues-at-once, 132-check-app-runs-two-issues-at-once]
prd: parallel-afk-runs
---

## What
A run at 2 or 3 on a real project's backlog with a real model, to see what the tests cannot: how long a worktree's setup takes per issue, how often a merge needs a session, what a merge session costs, and whether its merges are right.

## Acceptance
- A run at 2 or more finishes at least three issues, one of them blocked by another, on a real project.
- At least one merge was a merge session's, and the run's branch passes the project's tests afterwards.
- What it cost, and the merges' part of it, is written down.
- ROADMAP.md's "not tried yet" line for WFL-007 is changed to what was seen.
- Whether the built-in workflow's default should stay 1 is decided, and written where it is decided.

## Notes
- For a person: it needs a real account or key, and a look at the merges.
- A project with a slow setup script is the interesting case for the PRD's "reusing worktrees" being out of scope.
