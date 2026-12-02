---
title: Added folders for external agents
status: open
type: afk
blockedBy: [095-a-session-reaches-an-added-folder, 098-restart-the-agent-when-idle]
prd: session-settings
---

## What
A session on an external agent takes added folders. The app passes them as ACP `additionalDirectories` on `session/new` and `session/load` where the agent declares that capability; an agent that does not reaches them through the app's file requests only. A change takes effect at the agent's next start, which Settings offers through "Restart the agent when idle".

## Acceptance
- With the reference agent declaring the capability, an added folder reaches `session/new` and `session/load` as `additionalDirectories`; without it, it is not sent and the tab says the agent reaches it through the app's file requests.
- The agent's `fs/write_text_file` into the added folder is decided as one in the session's folder; into its `.git`, refused.
- Adding or removing a folder while the agent runs marks it for a restart, and the restart carries the new list.

## Notes
- Every agent is treated alike by its declared capability (HRN-001); no harness is special-cased in the window.
- The pinned Claude Code adapter declares the capability; record which presets do in the preset notes.
