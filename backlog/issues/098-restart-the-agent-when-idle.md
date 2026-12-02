---
title: Restart an external agent when it is idle
status: open
type: afk
blockedBy: [093-a-session-settings-tab]
prd: session-settings
---

## What
For an external agent, the Tools group says when its MCP servers or skills changed since it started, and "Restart the agent when idle" stops its process at the end of its turn, or at once when idle; the next message starts it again and loads the session, as after the idle stop.

## Acceptance
- With the reference agent, after an MCP server is enabled, the restart makes the agent's next `session/load` carry that server.
- Asked during a turn, the restart waits for the turn's end and stops nothing in the middle; a waiting approval is not cancelled.
- The transcript says the agent was restarted and why.
- For the built-in agent the button does not show: it reads servers and skills on every call.

## Notes
- SES-026 in REQUIREMENTS.md. The engine's idle stop (`stopIfIdle`, OQ-053) and the agent-files watch do the same thing today without a public call.
