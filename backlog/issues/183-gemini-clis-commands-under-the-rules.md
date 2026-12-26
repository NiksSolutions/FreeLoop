---
title: Gemini CLI's commands come under the rules
status: open
type: afk
blockedBy: []
---

## What
Found on 2026-12-26 (SEC-001, SEC-002). Gemini CLI 0.66.0 names the command it asks about only in the title of its question and sends no input. The app takes a command from the input alone, so for Gemini CLI it never knows one:
- `deny shell(touch *)` does not refuse its `touch made.txt`. The user is asked, and may allow it.
- `allow shell(touch made.txt)` does not let it through, and "Allow always" saves nothing, so every command asks.
- In bypass mode every command is refused while there is any deny rule for commands.

Nothing runs that should not, but the rules do not work for its commands. For Codex, Copilot CLI and OpenCode both rules held when tried the same way, and for goose `TestGooseKeepsToTheRules` tries them.

## Acceptance
- With the pinned Gemini CLI a deny rule refuses a command it matches without asking, in ask, accept-edits and bypass mode, and an allow rule lets one through.
- In bypass mode a command no deny rule matches runs.
- The card shows the command as for any agent, and "Allow always" saves a rule for it.
- What it asks about another tool, an MCP server's among them, is never taken for a command.
- That an agent names its command there is said in its preset, not by the agent's name in the code (HRN-001).
- `make verify-agents` tries a deny and an allow rule for a command with each pinned agent.
- The help's page on permissions (three languages) and "How far the claim goes" in VISION.md say what holds.

## Notes
- Its question has `kind: execute`, the title is the command word for word (`getDisplayTitle` of its shell tool), and the call's ID starts with the tool's name: `run_shell_command__…`.
- The title is what the model wrote, as a command always is, so it may only ever stand for the command and for nothing else, such as which tool is called.
- `agentCommand` in `internal/harness/acp/acp.go` reads the input, and its comment says Gemini CLI has the command there. An earlier version may have had.
