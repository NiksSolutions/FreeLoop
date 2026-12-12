---
title: A helper on another profile, with the parent's rules
status: open
type: afk
blockedBy: [136-starting-a-helper-asks]
prd: helper-sessions
---

## What
The agent may name a profile for a helper, so one agent hands work to another or to a cheaper model. A helper is never in a looser mode than its parent and starts with the parent's session rules.

## Acceptance
- A helper started with a profile runs that profile's agent and model; with none, the parent's.
- The start tool's description lists the profiles a helper may be, and an unknown one is refused with the list.
- The start's card names the profile and model the helper would run on.
- The helper's mode is the parent's or tighter; unattended only where the user chose it for the session's helpers.
- The parent's session rules are the helper's from its start: a command allowed for the parent's session does not ask in the helper.
- The user's choice of model and mode for helpers (`configure_subagents`) still holds for helpers on the parent's profile.

## Notes
- PRD decisions 2, 7 and 8.
- A helper on an external agent's profile shares the parent's folder as any helper does; a profile that cannot run in the parent's environment is refused with the reason.
