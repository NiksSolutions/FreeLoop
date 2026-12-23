---
title: "The microphone stays on after leaving a session while it opens"
status: open
type: afk
blockedBy: []
---

## What
From the review of 2026-12-23, at 5d890ad (GUI-050), reproduced with a failing test.
- **Leaving a session while the microphone is still opening leaves it recording** (`frontend/src/Dictation.tsx`): the cleanup stops the stream there is, and the one that arrives afterwards is kept, with nothing on screen to stop it.

## Acceptance
- A stream that arrives after the composer has gone is stopped at once, and so is one that arrives after dictation was cancelled.
- A test with a `getUserMedia` that answers late.
