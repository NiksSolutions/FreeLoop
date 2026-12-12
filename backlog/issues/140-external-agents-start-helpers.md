---
title: External agents start helpers through the app's MCP server
status: open
type: afk
blockedBy: [135-a-follow-up-and-a-stop, 136-starting-a-helper-asks]
prd: helper-sessions
---

## What
An external agent's session gets the helper tools from an MCP server the app gives it, so Claude Code, Codex and the others start, steer and wait for helpers as the built-in agent does.

## Acceptance
- The reference ACP agent's `session/new` lists the app's server, and through it the agent starts a helper, waits for it and gets its answer.
- The start asks once, on the engine's card; the agent's own permission request for calling the tool does not ask a second time.
- The socket's helper methods take the calling session and refuse a helper that is not its own.
- A helper's session is offered no helper tools.
- A session in a Docker environment is not given the server.
- A profile can turn the helper tools off.

## Notes
- PRD decisions 5, 6 and 13, and its open question: read how each preset's agent names an MCP tool in its permission request before deciding how the second question is answered, and close the question in the PRD with what was found.
- The server is a hidden entry of the app's own program over the official MCP Go SDK already in `go.mod`, as the optimizer's hook is an entry of it. No new dependency.
- SECURITY.md: the socket's new methods and why they add no power; ARCHITECTURE.md's as-built paragraph for the socket.
- Windows: the socket and the program's path there, as the optimizer's hook handles them.
