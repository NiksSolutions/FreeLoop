---
title: A merge session merges what cannot be fast-forwarded
status: open
type: afk
blockedBy: [125-two-issues-at-once-fast-forwarded]
prd: parallel-afk-runs
---

## What
When a reviewed issue's branch cannot be fast-forwarded, the run starts a merge session in the run's worktree: it merges the branch, resolves what conflicts, runs the tests and commits. Merges go one at a time, in the order the reviews finished. The Board's card stays in In review with "Waiting to merge" while another merge is ahead, then "Merging into the run", and is "Ready for your QA" only once merged. `git merge` is in the start dialog's list of commands to allow up front.

## Acceptance
- Two independent issues at 2: the first is fast-forwarded, the second gets one merge session, and both end ready for QA on the run's branch.
- The merge session runs on the run's AFK profile, the issues' model and effort, the run's mode, environment and rules, in the run's worktree.
- A merge counts only when the issue's branch is contained in the run's branch, no merge is in progress and nothing is uncommitted in the run's worktree; the agent's own word does not count.
- A conflict the merge session resolves and commits counts as merged.
- A merge session that ends without that leaves the step as a failed merge, with the issue's branch and worktree kept, and the run stops with the reason.
- While one merge is going, a second reviewed issue waits, and its merge starts when the first is counted.
- `git merge` reaches the run's sessions as a session rule only when the user allowed it in the dialog; otherwise the merge session's request waits in the attention view.
- A card's column and mark for "waiting to merge" and "merging" (frontend test), and "Waiting for you" when the merge session asks for something.
- Under the sandboxed environment, where it is available, a merge session can merge in the run's worktree.

## Notes
- PRD decisions 3, 5, 6, 7, 12 and 13: merging is two more states of the issue's step, not a step of its own; the step keeps the merge session's ID.
- The last acceptance line answers the PRD's open question. If the sandbox refuses the merge, stop and write what it refused into the PRD's open questions; do not loosen the sandbox in this issue.
- The merge session's prompt belongs to the workflow file, beside the AFK prompt, with the built-in workflow giving one.
- The new marks in English, German and Dutch. Update WFL-007's "as built" and GUI-016's wording for In review.
