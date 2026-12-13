---
title: A helper reports to a parent that is idle
status: done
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

## Done
- What the parent was given is a `helper` event with `told: true`, recorded by a wait, by `task`, or by the report; a new state of the helper clears it. Each state is marked told before it is sent, so it is sent once at most; a crash between the mark and the message would lose the report rather than repeat it.
- The report is one message for every helper with news, a turn of the parent's own with `via: helpers`, which the window marks "Sent by Freeloop: what this session's helpers did". It is sent when a helper settles with the parent idle, and after each of the parent's turns (`afterParentTurn`, which waits for the turn's runtime to be free and also leaves the notice naming helpers still working).
- After a restart `restoreHelpers`, the schedule loop's first step, follows again the helpers the parents' transcripts recorded, records a state that changed while the app was closed (a helper cut off is stopped), and reports. A child with no `helper` event in its parent, a subagent from before these, is left alone.
- A helper whose start failed is marked told, since the agent heard of it from the start.
- Stopping a parent's turn does not stop its helpers: one that finishes later starts a new turn of the parent with its report.
- The ten-times race runs of the helper tests passed with no race found.
