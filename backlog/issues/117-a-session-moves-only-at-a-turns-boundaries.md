---
title: A session moves in the sidebar only at a turn's boundaries (1.0.2)
status: done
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

## Done, 2026-12-06
- The order is a fold over events (`foldSessions` and `moves` in `frontend/src/eventBatch.ts`). A session moves to the front on `turn_started` (a prompt), `turn_ended`, `permission_requested` (a permission request or an agent's question) and a `session_status` of `waiting_permission`, `waiting_input` or `error`: a prompt whose agent cannot start ends in an error with no turn. Every other event changes the session where it is; of several moved in one batch, the one moved last comes first.
- A read from the engine, which lists sessions by their last event, keeps the window's order (`mergeList`): a session the window lists stays where it is; first come those created since the read was asked for, then those the window did not list yet (all of them on the first read), in the read's order. Grouped by date, a day keeps the list's order rather than sorting by the minute (`dateGroups`); SES-021's acceptance says so.
- ⌘1 to ⌘9 open the sessions in the order shown. `sidebarView` in the new `frontend/src/sidebar.ts` gives the groups, what is shown top to bottom and each session's place; `placeOfDigit` and `digitShortcut` map a key to a place and back, for the key handler, a row's `aria-keyshortcuts` and the palette. A row in a collapsed project no longer claims `Meta+0`.
- A frame's sidebar work is one pass over the list: `sidebarView` builds subagents by parent, projects by ID and the places once, and a row asks those maps; the fold indexes the list once a batch instead of searching it for each event, unread is a set, and a read is merged through maps. Drafts and history are pruned, and panes of deleted sessions emptied, when `idsOf` gives a new set, which happens only when a session comes or goes. Measured with counting proxies, 3,000 sessions with one streaming 50 tokens a frame: about 26,000 field reads a frame, against about 16 million before.
- Tests: `eventBatch.test.ts` (two sessions streaming keep their places; each moving event; the last moved first; a read keeps the order; a 3,000-session fold and merge counted; `idsOf` stays the same object through 50 batches), `sidebar.test.ts` (grouping, subagents, the keys following the shown order through streaming and a turn's end, a 3,000-session frame counted in both groupings) and `filters.test.ts` (a day keeps the list's order). The order and counting tests failed on the code before.
- `scripts/appcheck/scenario.js` has no step on the sidebar's order or on ⌘1 to ⌘9, and needed no change.
