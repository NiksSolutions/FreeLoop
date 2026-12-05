---
title: Verify first: the token optimizer's read-only shortcut
status: open
type: afk
blockedBy: []
prd: fixes-after-the-1-0-review
---

## What
Find out whether, with a token optimizer on, an external agent's rewritten command is judged read-only against the wrong folder, with an attached option value (`grep -f.env`) skipped, or for `git show HEAD:.env`, and tighten the shortcut where it is.

## Acceptance
- Each of the three cases is shown end to end to ask or not to ask, and recorded here.
- Any that wrongly does not ask now asks, with a test.

## Notes
- `internal/permission/readonly.go`. SEC-017. Neither release waits for this.
