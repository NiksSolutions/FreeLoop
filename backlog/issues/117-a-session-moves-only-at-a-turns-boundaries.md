---
title: A session moves in the sidebar only at a turn's boundaries (1.0.2)
status: open
type: afk
blockedBy: []
prd: fixes-after-the-1-0-review
---

## What
A session moves to the front of the sidebar when it is prompted, when its turn ends and when it starts waiting for the user. Streaming does not move it. ⌘1 to ⌘9 follow that order. The sidebar's work per frame no longer grows with the square of the session count.

## Acceptance
- The order is a pure function over events: two sessions streaming at once keep their places; a turn's end, a prompt and a permission request or question move a session to the front.
- ⌘1 to ⌘9 open the session shown at that place.
- With 3,000 sessions and one streaming, a frame's sidebar work does not scan all sessions per row, and drafts and history are not pruned on every batch.

## Notes
- `eventBatch.ts` and the sidebar in `App.tsx` (`subagents()`, `indexOf`, the prune effect).
