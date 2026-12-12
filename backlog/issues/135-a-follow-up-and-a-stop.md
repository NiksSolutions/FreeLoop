---
title: The agent sends a helper a follow-up and stops one
status: open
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
