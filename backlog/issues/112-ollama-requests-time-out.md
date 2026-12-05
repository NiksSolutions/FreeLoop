---
title: Ollama requests time out when the server goes silent (1.0.2)
status: open
type: afk
blockedBy: []
prd: fixes-after-the-1-0-review
---

## What
A turn on Ollama ends with a timeout when the server accepts the request and sends nothing, with a longer allowance before the first byte for a model that is loading.

## Acceptance
- A stand-in server that goes silent ends the turn with the stall error and frees the provider's slot.
- A stand-in that answers after a long load within the allowance works.
- Whether Ollama needs `options.num_ctx` sent for the window the adapter reports is checked against Ollama's documentation; the adapter sends it only if that is so, and the issue records what was found.

## Notes
- The Ollama adapter is built with a bare client in `internal/engine/providers.go`; the stall transport is in `internal/provider/stall.go`.
