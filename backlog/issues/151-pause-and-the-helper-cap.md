---
title: "A paused run still starts queued issues, and follow-ups pass the helpers' cap"
status: done
type: afk
blockedBy: []
---

## What
From the review of 2026-12-23, at 5d890ad (WFL-005, HRN-023), both reproduced with failing tests.
- **A paused AFK run starts the issues already in the queue** (`PauseAFK` in `internal/engine/afk.go`, `runQueue` in `queue.go`).
- **`send_helper` starts turns past `sessions.helpersAtOnce` and on a profile a budget holds** (`internal/engine/helpers.go`): `helperRoom` is asked by a start only. This is not the accepted finding 52, which is about two starts at the same moment.

## Acceptance
- While a run is paused none of its tasks starts; resuming starts them in order.
- A follow-up that would be one working helper too many, or whose profile a budget holds, is refused with the reason a start gives. One to a helper that is working already queues as before.
- Tests for each.
