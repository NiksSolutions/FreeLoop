---
title: Allow rules for MCP tools hold for Claude Code
status: open
type: afk
blockedBy: []
---

## What
Decided on 2026-12-26 (OQ-069; SEC-002, MCP-004): an allow rule for an MCP tool is to hold for Claude Code, and for no other external agent for now.
- **Today every such call asks.** For an external agent an allow rule goes by the call's kind (`acp:other`), so `allow mcp__github__list_issues` holds for the built-in agent alone, and "Allow always" saves nothing for an MCP call of Claude Code's. Whoever lets it read GitHub's issues is asked every time.
- **The server's name does not settle whose tool it is.** Claude Code may have a server of the same name in its own settings, or take one from the project. It says where a server comes from: `mcpServer.source` in its mark is `dynamic` for one given to it at its start (seen on 2026-12-26 at its pinned version).

## Acceptance
- With `allow mcp__github__list_issues` a call of that tool by Claude Code runs without asking, when its mark says that the server was given to it at its start. A rule for all of a server's tools (`mcp__github__*`) does the same.
- It still asks when the mark names another source or none, so a server of that name in Claude Code's own settings gets nothing from the rule.
- "Allow always" on such a call's card saves the rule, and the card names the tool it is for, as for the built-in agent.
- A deny rule still wins, plan mode still refuses, and a protected path still holds.
- For Codex, goose, OpenCode, Gemini CLI, Copilot CLI and the agents from the registry nothing changes.
- "Would this be allowed?" and the rule forms say for which agents an allow rule for an MCP tool holds.
- `make verify-agents` runs the real Claude Code with a server the app gave it and one of the same name in its own settings.
- SEC-002 in REQUIREMENTS.md, "Allow rules are as they were" in SECURITY.md and the help's page on permissions (three languages) say what holds.

## Notes
- `internal/harness/acp/mcptool.go` reads the mark, and `Request.Names` in `internal/permission/mcprules.go` is what deny rules and guard hooks go by. An allow rule needs a name of its own on the request, set only where the source is known, so that `MCPTool` stays what every agent may claim.
- When Claude Code's pinned version moves, look at the mark again: its SDK's documentation says to trust the source and not the name.
- A call's arguments can matter as much as its tool (`delete` in a tool that also reads). The rules for the built-in agent do not look at them either; this issue does not change that.
