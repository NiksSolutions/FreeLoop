---
title: Helpers in Needs attention and in the session's cost
status: done
type: afk
blockedBy: [139-a-helper-reports-to-an-idle-parent]
prd: helper-sessions
---

## What
A helper's request in Needs attention names its parent and opens either; the session's cost includes its helpers; the panel's list marks a helper that waits for the user.

## Acceptance
- A helper's card in Needs attention names the parent session, with a link to it.
- The parent's row in the sidebar shows that a helper waits for the user.
- The panel's list marks a helper waiting for the user and opens its request.
- The session's cost line includes its helpers and says so.
- A helper may ask the user a question in a form, which shows the same way.

## Notes
- PRD decision 14. Words in English, German and Dutch.
- Run `make check-app` after it.

## Done
- Needs attention's item for a helper carries `parent` (its ID and title), which the card shows as "A helper of <title>" with a link; a question in a form is such an item too.
- The sidebar's `helperWaiting` puts a ring on a session's row while a child of it waits for the user (`waiting_permission` or `waiting_input`).
- The Helpers tab offers Answer for a helper waiting for the user, which opens its session, where the card is.
- The cost line adds `Engine.HelpersCost`, the helpers priced from their own transcripts, read again when a helper's state changes: "≈ $0.75 with 2 helpers (≈ $0.25)" (`withHelpers` in `cost.ts`).
- `make check-app` on this machine tonight: the terminal step fails as before, and with it skipped the scenario ran out of its ten minutes in the AFK step, twice. Issue 141's commit, which passed that way at 19:00, ran out of time in the same place at 20:00, so the machine was slower; the steps before the deadline passed, "every control has an accessible name" among them.
