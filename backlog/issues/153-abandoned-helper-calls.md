---
title: "A helper's answer is lost when the agent gave up on waiting for it"
status: open
type: afk
blockedBy: []
---

## What
From the review of 2026-12-23, at 5d890ad (HRN-023), the first reproduced with a failing test, the second read in the code only.
- **`wait_helpers` hands its answer to a call nobody reads any more** (`internal/rpc/rpc.go`, `internal/engine/helpers.go`): the call runs under the server's context, not the connection's. An external agent whose tool call timed out loses the answer, and the helper is marked as told, so it is not reported either.
- **An abandoned `start_helper` still starts its helper**, once the user allows it.

## Acceptance
- A call's context ends with its connection. A state is marked told only once the answer was written.
- After an abandoned wait, the next wait or the report after the turn has the answer; an abandoned start's request goes away.
- Tests over a real socket.
