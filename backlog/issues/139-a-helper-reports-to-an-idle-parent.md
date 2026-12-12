---
title: A helper reports to a parent that is idle
status: open
type: afk
blockedBy: [134-a-helper-in-the-background]
prd: helper-sessions
---

## What
A helper that settles while its parent is idle is reported into the parent's conversation as the parent's next turn. A parent whose turn ends with helpers still working says so.

## Acceptance
- A helper settles while the parent is idle: the parent gets one turn with the helper's name, state and answer.
- A helper settles while the parent's turn runs: nothing is sent then; the parent's next wait returns it, and if the turn ends without one, the report follows as a turn.
- A helper waiting for the user is reported as waiting, once.
- What a wait already returned is not reported again.
- The app stopped and started between a helper's settling and the report: the parent gets it once.
- A parent's turn that ends with helpers working leaves a notice naming them.
- The panel's list shows whether each helper's answer reached the parent (frontend test).

## Notes
- PRD decisions 1, 10 and 15. The reported state is an event in the parent's transcript, which is what makes it once.
- The engine hears of a helper's turn end inside the store's append: anything it sends goes on a goroutine of its own.
