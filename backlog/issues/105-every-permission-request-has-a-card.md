---
title: Every permission request has a card in its session (1.0.1)
status: open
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
