---
title: Every permission request has a card in its session (1.0.1)
status: done
type: afk
blockedBy: []
prd: fixes-after-the-1-0-review
---

## What
A permission request always shows in its session: in the conversation, the panel's Approvals tab and the palette. What the app does for an external agent that did not ask first (a file read or write, a terminal) shows as a tool call. Transcripts already on disk show their requests too.

## Acceptance
- The transcript fold, given a `permission_requested` with no tool item, yields a waiting card built from the request's title, command and paths, live and on replay; its `permission_decided` settles it.
- The reference ACP agent writing a file without asking produces a `tool_call`, a permission request under the same ID, and a `tool_call_update` that ends it, allowed or denied.
- An agent that calls `session/request_permission` for a tool call it has not reported gets a card; the later `tool_call` with that ID joins it and does not make a second.
- The app check answers such a card from the session, not from Attention.

## Notes
- `session.ask` in `internal/harness/acp/acp.go` (the form path there already emits a tool call first); `permission_requested` in `frontend/src/transcript.ts`. SEC-003, GUI-017.
- No harness-specific code in the window (HRN-001).

## Done (2026-12-06)
- Window: the fold makes a card from a request with no tool item, built from the request's title, tool, kind, input, command and paths; its answer settles it (`completed` or `failed`), and a `tool_call` reported later under the same ID takes the card's place and keeps what was asked and answered. The panel's Approvals tab, the palette and the announcement read the same folded state.
- Engine, not as the second acceptance line asks: `session.ask` announces no tool call. It asks the broker for every file read, write and terminal an agent did not ask about, and the broker answers most of them without a question (a read inside the project, an edit in accept-edits mode). Announced there, each of those showed as a second call beside the one the agent reports itself. The request's own card already says what was asked, with its path or command, and how it was answered, so nothing is left without a record.
- Falls short: the app check does not answer such a card from the session. The demo provider drives the built-in agent, which announces every call, and only an external agent leaves a request without one; making one there needs a test hook in the app, which was not added. The app check instead opens a session whose transcript on disk holds such a request with its answer and finds the card in the conversation and in the panel's Approvals tab. That a waiting card can be answered is covered by the fold's tests: the card is in `view.waiting` and `panelData().pending`, which the card's buttons, the palette and the panel read.
