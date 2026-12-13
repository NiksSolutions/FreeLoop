---
title: The agent sends a helper a follow-up and stops one
status: done
type: afk
blockedBy: [134-a-helper-in-the-background]
prd: helper-sessions
---

## What
The agent can send a helper another message, whose answer the next wait returns, and stop a helper's turn.

## Acceptance
- A follow-up reaches the same helper session; the wait after it returns the second answer, not the first.
- A follow-up to a helper whose turn runs waits for that turn's end, as any prompt does.
- Stopping a helper cancels its turn; the wait returns it as stopped.
- Sending to, waiting for or stopping a session that is not the caller's helper is refused, and so is one that was archived.
- The panel's list shows a helper working again after a follow-up.

## Notes
- Tools `send_helper` and `stop_helper`. The ownership check belongs in the engine's service, since issue 140's socket methods rely on it.

## Done
- A follow-up queued behind a running turn keeps the helper working when that turn ends: the watch counts follow-ups whose turns have not begun. Without it, a wait already under way returned the first turn's answer as the follow-up's; the test starts its wait before the first turn ends, and fails without that count.
- A stopped or failed turn drops the count, as `stopTurn` drops the queue. A queue dropped some other way (the agent exiting mid-turn) could leave a helper shown working until the wait's timeout; not seen, not tested.
- Stopping a helper that is not working leaves it as it is, and the tool says so.
- No change in the interface beyond the fold test: the Helpers tab already shows the state the parent's transcript records.
