---
title: Approval keys answer only a card on screen (1.0.1)
status: done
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

## Done, 2026-12-06
- The rule (`approvalShows` in `src/shortcuts.ts`): the card is in no collapsed `<details>` and its whole approval block lies inside the conversation's visible area; a block taller than the area counts once its buttons lie wholly inside it. Measured when the key is pressed; a key that finds no such card is not taken.
- The grace period is kept by the request's ID and runs from when the card came into view (`ApprovalSight`, which replaces `ApprovalTarget`); `src/approvalSight.ts` reads the page for both and follows where the card is for the control.
- The control is `ApprovalJump` in `SessionView.tsx`, a button over the conversation's upper or lower edge. It opens a collapsed card and scrolls the card to the centre (`revealApproval`); for a card not drawn at all it uses the search hit's jump.
- A tool call reported again while its request waits joins its card (`transcript.ts`).
- Falls short, or was decided here:
  - The ⌘ forms pass the same check as the letters. With the card out of view, ⌘↩ in the message box is left to the message box.
  - After the control is used the focus is not moved to the card: on one of its buttons, a second Enter would decide the request with no grace period. The button goes once the card shows, so the focus falls to the page, where Y, A and N then work.
  - For a card not drawn at all (far above or below what the conversation draws), the control's jump centres the card's item, not its approval block; if the block is still out of view the control stays and a second use centres it. Not covered by the app check.
  - A card on screen behind something that is not a modal dialog, such as an open menu, still counts as on screen.
  - Needs attention is unchanged: its current request is drawn on its own page.
