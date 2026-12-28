---
title: "External agents: a command that never started reads as a success, and Stop can hang"
status: done
type: afk
blockedBy: []
---

## What
From the review of 2026-12-23, at 5d890ad (HRN-005), the first three reproduced with failing tests, the last two read in the code only.
- **A command that could not start is reported as exit code 0** (`internal/harness/acp/acp.go`, `terminal/wait_for_exit` and `terminal/output`): the terminal's `err` is never read, so a missing test runner looks to the agent like a pass.
- **A killed command is reported as exit code -1**, which ACP does not allow (an unsigned number, or a signal). An agent that checks the schema fails the call.
- **Stop does nothing when the agent no longer reads its input** (`Prompt`): `conn.Cancel` waits for the connection's write lock before the `cancelWait` timer starts, so the turn never ends and the agent is not killed.
- **A file an agent writes through `fs/write_text_file` asks without its text**: `ask` sends no input, so the card names a path only (GUI-006).
- **A diff in an agent's first `tool_call` is dropped** (`frontend/src/transcript.ts`): the fold keeps `content` from updates only, so the card shows it once the call is updated.

## Acceptance
- A command that cannot start gives the agent the error as output and code 127; a killed one gives its signal and no code.
- Stop ends the turn within `cancelWait` of an agent that reads nothing.
- The request for a file write shows the change, on the desktop and on the phone; a diff in the first `tool_call` shows.
- Tests for each, with the reference agent where it can.

## Done
All five. Also fixed, being the same: an edit an agent shows only with its request, as Gemini CLI does, asked with a path alone in the attention view and in the phone's list.
