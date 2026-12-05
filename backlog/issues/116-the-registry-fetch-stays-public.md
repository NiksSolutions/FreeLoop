---
title: The MCP registry fetch follows no redirect to a private address (1.0.2)
status: open
type: afk
blockedBy: []
prd: fixes-after-the-1-0-review
---

## What
Browsing the MCP registry follows no redirect to a loopback or private address, unless the configured registry is itself local.

## Acceptance
- A registry answering with a redirect to `127.0.0.1` or a LAN address is refused.
- A registry configured on a local address still works.

## Notes
- `internal/engine/mcpregistry.go` uses the default client; `publicClient()` is what the other fetches use (SECURITY.md row 16).
