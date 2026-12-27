---
title: An OpenCode command that starts a subagent never ends
status: open
type: afk
blockedBy: []
---

## What
Found on 2026-12-27 with OpenCode 1.19.5 on a stand-in model, while its subagents were looked at (issue 182; HRN-005, SEC-003). Version 1.2.0 does the same.
- **`/review`, a command of OpenCode's own, does not end** once its subagent wants to run a command that has to be asked about. No card appears, and the session goes on working until the user stops it. A command of the user's with `subtask: true` does the same.
- **The question reaches nobody.** A subagent works in a session of its own, and OpenCode passes on over ACP only what the session the app started asks (reported there: anomalyco/opencode, issue 67598).
- The model itself starts no subagents any more: the app leaves OpenCode's `task` tool out since issue 182, for this reason. A command starts its subagent without that tool.

## Acceptance
- `/review` in an OpenCode session ends. It does what it can without a question, or the session says why it cannot run and what to do instead.
- The same holds for a command of the user's or of a trusted project's with `subtask: true`, or one that names an agent that is a subagent.
- Nothing a subagent does runs without a question that Freeloop would ask, or refuse, in the session's own agent.
- A command without a subagent runs as before.
- `make verify-agents` runs `/review` with the pinned OpenCode.

## Notes
- By OpenCode's documents a command with `subtask: false` runs in the session itself, and `OPENCODE_CONFIG_CONTENT`, which the app sets already, could say so of a command. Not tried. The app would have to know the commands' names before OpenCode starts, and for `/review` it might have to bring the whole command.
- When OpenCode's pinned version moves, look first whether it passes a subagent's questions on. If it does, the `task` tool can come back too: the preset's comment in `internal/config/presets.go` says what stands in its way.
