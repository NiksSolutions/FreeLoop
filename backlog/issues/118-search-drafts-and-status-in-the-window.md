---
title: Search results show, drafts stay, a suggestion leaves the status (1.0.2)
status: done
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

## Done, 2026-12-06
- Search: the results were shown only when the text searched for equalled the box's text, which a tag or a run of spaces changes. `searchText` and `foundFor` in `frontend/src/search.ts` compare the words searched for (`parseQuery`'s text) instead, and `newestSearch` numbers the searches so only the newest one's reply, or failure, is shown; one for "ab" after "abc" was asked, or after the box was emptied, is dropped. The results are not narrowed by the query's tags, as before: the tags filter the list.
- Drafts: `boxChange` in `frontend/src/drafts.ts` says what a command, a stage or a rewind does to the box. Chosen in the palette, a mode command and an MCP prompt leave the draft (the prompt no longer clears it once it runs); "Start workflow…", a command with text, the stage strip's Next and a rewind put their text in an empty box and ask before replacing a draft (`composer.replaceDraft`, in English, German and Dutch, through `ask`). Chosen as its `/name` is typed in the box, a command takes the name's place and what follows the name stays; an MCP prompt typed so clears only its name once the engine has it (`commandWord`).
- Status: `limitAside` in `internal/engine/limit.go` is the limit for calls outside a turn: the commit message and the pull request's text (`complete` in `changes.go`) and a hand-off's summary (`handoff.go`), which had the same fault. One that waits for a slot shows the session queued, then gives back the status it had (idle, or archived) instead of running, unless something changed it meanwhile; beside a running turn it leaves the status to the turn. A turn's calls go through `limit` as before.
- Panes: `openFrom` in `frontend/src/workspace.ts` opens a fork, a hand-off or a continuation in the pane of the session it was made from, made active, also when the user moved to another pane meanwhile; with that session in no pane, in the active one as before. `onForked` in `App.tsx` uses it.
- Tests: `search.test.ts` (the words searched for, results for `auth #backend` and `foo  bar`, the late reply for "ab" dropped), `drafts.test.ts` (the rule for each source, in the box and from elsewhere), `workspace.test.ts` (a late fork's pane) and `TestASuggestionThatWaitedLeavesTheSessionIdle` in `internal/engine/limit_test.go`, which failed with the session left "running" before the change.
- Documents: SES-023 has an as-built note on what may replace a draft; ARCHITECTURE's workspace paragraph says where a fork or hand-off opens.
- App check: `scripts/appcheck/scenario.js` had no step on the sidebar's transcript search, the stage strip's Next, "Start workflow…", a rewind or a hand-off, and nothing in it relied on the old behaviour. A step is added after "earlier prompts come back": `read  notes` and `read notes #nosuchtag` show search hits, and the session's own mode command from the palette leaves a typed draft. The cases that ask are not driven there, since the question is a native dialog.
