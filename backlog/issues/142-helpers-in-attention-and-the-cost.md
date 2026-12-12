---
title: Helpers in Needs attention and in the session's cost
status: open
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
