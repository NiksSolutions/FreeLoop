---
title: "Phone app: a draft lands in another session, typed text is wiped, pairing hangs"
status: done
type: afk
blockedBy: []
---

## What
From the review of 2026-12-23, at 5d890ad (GUI-052), the first three reproduced with failing tests, the last read in the code only. All in `frontend/src/phone/PhoneApp.tsx`.
- **A draft for one session lands in another** when a notification is tapped while typing: the session's screen is kept for the new one.
- **Text typed while a message is being sent is wiped** when the answer comes.
- **Pairing hangs after one failed poll**: the phone stops asking whether the computer said yes.
- **A second notification for the same session may not open it** after going back, since the address does not change.

## Acceptance
- Each session's draft stays with it. Sending clears only what was sent.
- A failed poll is tried again until the code runs out, and then the page says so.
- Tapping a notification opens its session every time.
- Tests for each; `make check-app` passes.

## Done
Built 2026-12-28; the drafts themselves were already kept apart since issue 157 (`useKept.ts`).
- One more of the first kind: a message waiting for the passkey stayed on the screen of the session a notification opened, and confirming then sent that session's draft. Each session now has a screen of its own.
- The server says how many seconds the code is good for, and `expired` once it ran out, which the phone showed as the computer's no.
- The address names the session shown and none once it is left, so a reload opens the same session too.
