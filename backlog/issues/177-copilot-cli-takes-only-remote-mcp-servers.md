---
title: Copilot CLI refuses the app's local MCP servers, and nothing says so
status: open
type: afk
blockedBy: []
---

## What
Found on 2026-12-26 at aad89d6, while deny rules for MCP tools were built (MCP-004, SES-026), by running Copilot CLI 1.0.109 on a stand-in model.
- **Copilot CLI takes only remote MCP servers from a client.** Its log says `Rejecting non-http/sse MCP server "github" from client`; the agent goes on without the server's tools and says nothing.
- **The session lists those servers as the agent's all the same.** Whoever misses a tool looks for the fault in the server.
- The app's own server for helpers (HRN-023) is a local one too, so by the same rule Copilot CLI cannot start helpers. That was not tried.

## Acceptance
- In a session on Copilot CLI, the Tools group of the Settings tab shows a local server as not given to this agent, with the reason. A remote one is listed as today.
- What an agent takes is said in its preset, not by its name in the code (HRN-001).
- The help's page on skills and MCP says it, in English, German and Dutch, and so does MCP-004.
- Whether helpers work in Copilot CLI is tried, and HRN-023 says what was found.
- `make verify-agents` fails when a new version of Copilot CLI takes local servers, so that the note goes away again.

## Notes
- The protocol has every agent take local servers, so its capabilities do not say it.
- Offering the app's local servers to such an agent over a loopback address would give it the tools. That is a feature of its own: each server would need a key per session, and any program on the computer could try the port.
