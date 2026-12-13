---
title: External agents start helpers through the app's MCP server
status: done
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

## Done
- The PRD's open question is closed in the PRD, from the pinned adapters' code: Claude Code's marks an MCP tool's question `_meta.claudeCode` (`toolName`, `mcpServer.name`), Codex's asks only for an MCP call Codex wants approved, marked `is_mcp_tool_approval`, for a call it reported as `mcp.<server>.<tool>`. The ACP client's `ownTool` answers such a question about the app's own server as a think call through the broker. Gemini CLI, OpenCode and Copilot mark neither, and ask twice for a helper.
- The server is `internal/helpermcp`, named `freeloop_helpers`, this program run as `helper-mcp <socket> <session>`; it dials the socket per call. The socket's `helpers.start`, `.send`, `.wait`, `.stop` and `.profiles` go to `Engine.StartHelper` and its siblings, which refuse a helper's session, an archived one and a profile with `helpers: false`, and tie the call to the session's running turn.
- `helpers: false` in a profile also takes the built-in agent's helper tools and `task`.
- The tools' names, descriptions and answers moved to `harness.HelperTools` and `harness.Helper*Text`, which the built-in agent uses too.
- The server is given once the app serves the socket (`SetHeadlessSocket` in the app's main); a session started before that, or with the socket not served, has none.
- The end-to-end test is in `internal/rpc/helpers_test.go`: the reference agent gets `acptest.PromptHook`, since `acptest` may not start the server's process itself (ENV-001). It asks about `start_helper` as Claude Code's adapter does; the user is asked once.
- Not run with a real Claude Code or Codex: issue 144.
