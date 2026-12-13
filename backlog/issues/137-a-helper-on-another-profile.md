---
title: A helper on another profile, with the parent's rules
status: done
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

## Done
- `harness.Subagents.Start` takes a `HelperRequest` (description, prompt, profile); `Profiles` lists what a helper may be. The engine's `startHelper` takes the same request, for issue 140's socket.
- The profiles a helper may be are the app's and a trusted project's, without the demo's and without any whose agent cannot start (`helperProfiles`); a profile whose provider is gone is refused with the reason before anything is asked.
- On another profile the helper gets no provider, model or optimizer from the parent: `CreateSession` takes them from the profile. The card's model is what the profile names, else its provider's default; for an external agent that names none it says "the model its agent chooses".
- Mode: the tighter of the parent's (or the user's choice for its helpers) and the profile's start mode. A profile cannot be in bypass, so the test's loose profile is accept-edits.
- The parent's session rules are added to the helper as session rules before its prompt, so its transcript records them; a later rule in the parent does not reach a helper already started.
- A helper on an external agent's profile was not run in a test: issue 140 brings the reference agent into the helper tests.
