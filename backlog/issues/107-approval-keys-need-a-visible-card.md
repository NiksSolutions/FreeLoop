---
title: Approval keys answer only a card on screen (1.0.1)
status: open
type: afk
blockedBy: [105-every-permission-request-has-a-card]
prd: fixes-after-the-1-0-review
---

## What
`y`, `a` and `n` decide a request only when its card is on screen: inside the conversation's visible area and not in a collapsed tool card. The grace period starts when the card becomes visible, and anew for each request. A request waiting out of view shows a "Permission needed ↓" control at the conversation's edge that scrolls to it and decides nothing.

## Acceptance
- With the waiting card scrolled out of view, or inside a collapsed tool card, an approval key decides nothing.
- A key pressed within the grace period of the card becoming visible decides nothing.
- A second request on the same tool call starts its own grace period.
- A repeated `tool_call` with an existing ID leaves no dead waiting card that takes the keys.
- The control shows while a request waits out of view, scrolls to the card, is reachable by keyboard and has its words in each language.
- A key pressed while the card is visible and focus is elsewhere in the pane still answers (GUI-017).
- The app check: scroll up, trigger a request, press `y`, nothing is decided; use the control, then answer.

## Notes
- `ToolView.tsx`, `ApprovalTarget` and `approvalKey` in `src/shortcuts.ts`, the centring jump in `useConversationScroll.ts`. Keep the visibility rule and the grace pure functions with unit tests.
