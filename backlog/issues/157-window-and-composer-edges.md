---
title: "The window forgets: an empty fork, a message that looks unsent, a profile reset"
status: done
type: afk
blockedBy: []
---

## What
From the review of 2026-12-23, at 5d890ad, the first four reproduced with failing tests, the last three read in the code only.
- **A fork or hand-off made in a session's own window stays empty** (`frontend/src/heldTranscripts.ts`, `App.tsx`; SES-009): only the window's first session is held. The case in `heldTranscripts.test.ts` asserts this and has to change.
- **A message on its way looks unsent after leaving the session and coming back** (`SessionView.tsx`; SES-023), so it is easily sent twice.
- **Trusting a new folder resets the profile and model already chosen** (`NewSession.tsx`).
- **A search hit's mark never goes away while the session streams** (`useConversationScroll.ts`).
- **Text in the right panel is lost on changing its tab**: comments on a plan, a commit message, a pull request's title and description (`PlanReview.tsx`, `DiffPanel.tsx`).
- **Files attached just before leaving a session are lost** while they are still being read (`ComposerAttachments.tsx`).
- **Deleting a session from the sidebar can leave the page the user is on** (`App.tsx`).

## Acceptance
- Each is confirmed first, then fixed with a test. One that turns out not to happen is noted here.
- `make check-app` passes.

## Done
All seven happened, seen in the app before the fix. The app check has a step for each, which failed on the code before it. Also fixed, being the same: the phone's message box lost its text on going back to the list, and the plan's card in the conversation did not send the comments written in the panel.
