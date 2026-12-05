---
title: Search results show, drafts stay, a suggestion leaves the status (1.0.2)
status: open
type: afk
blockedBy: []
prd: fixes-after-the-1-0-review
---

## What
Three small faults in the window and one behind it:
- Transcript search results show for every query, including one with a tag or a double space, and an older query's late reply does not replace a newer one's.
- A palette command, a workflow stage or a rewind does not replace text typed in the message box: a mode command leaves it alone; the others put their text in only when the box is empty, or ask first.
- A commit-message or PR-text suggestion that waited for a provider slot does not leave an idle session "running".
- A hand-off or fork that returns late opens in the pane it was started from, not whichever is active.

## Acceptance
- `auth #backend` and `foo  bar` show their results; a reply for "ab" after "abc" is dropped.
- With a draft typed, `/plan` from the palette, an MCP prompt, "Start workflow…", the stage strip's Next and a rewind each leave the draft or ask.
- A suggestion on an idle session with the provider's slots full ends with the session idle.
- A hand-off started in one pane opens there after the user moved to another.

## Notes
- `App.tsx` (search), `SessionView.tsx` (`runPrompt`, `chooseCommand`, `nextStage`, `rewind`), `engine/limit.go` from `complete()`. SES-023.
