---
title: Try Claude Code handing work to a Codex helper
status: open
type: human
blockedBy: [143-check-app-and-help-for-helpers]
prd: helper-sessions
---

## What
On a real project, with real agents: a Claude Code session starts a Codex helper and another on Claude Code, sends a follow-up, waits, and uses their answers.

## Acceptance
- The start's card appears once per helper and says the right agent and model.
- The answers arrive in the parent, and the helpers' cost shows in the parent's.
- What went wrong or felt wrong is written into the roadmap.

## Notes
- Needs the agents signed in; an agent cannot do this unattended.
