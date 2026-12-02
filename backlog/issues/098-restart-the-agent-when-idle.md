---
title: Restart an external agent when it is idle
status: done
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

## Done
2026-12-02. `Engine.RestartAgent` sets `runtime.restart` and then stops the runtime if it is idle (`stopIfIdle`); the turn loop, where a turn ends with nothing queued, stops it then, so a restart asked during a turn keeps its waiting request and its queued messages. Asking first and stopping after means a turn that ends in between still restarts. `SessionTools` now says `Changed` (what a running external agent started with against what it would start with now) and `RestartPending`. The reference agent (`acptest`) reports the MCP servers it got on `session/load` too, which the test needs. Help, Skills and MCP, also had the composer's resource button still as "MCP resource…" (it is the plug since b024519); fixed in en, de and nl.
