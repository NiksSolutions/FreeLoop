---
title: Ollama requests time out when the server goes silent (1.0.2)
status: done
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

## Done, 2026-12-06
- The bare client was the adapter's own default (`ollama.New`), not the engine's. It now uses `provider.LoadingClient` (`stall.go`): the stall guard with `LoadTimeout`, 15 minutes, until the body's first byte, since Ollama sends not even its headers until the model is in memory and the prompt read; after that byte `StallTimeout`, 5 minutes, as for the other adapters. The error is the stall error the harness retries (PRV-010) and names the server: "the provider stopped responding (Ollama at …)".
- Checked: `TestALoadingServerHasLongerForItsFirstByte` (headers first or not, quiet after the first byte, silent); `TestASilentServerStalls` in the adapter (silent, quiet after a line, a load longer than `StallTimeout` within the allowance); `TestASilentOllamaEndsTheTurn` in the engine (a session on a silent stand-in ends its turn with the stall error after a call and three retries, and no slot is held; it takes about 9 seconds, the retries' own waits). With the old bare client the adapter's test hangs.
- `num_ctx`: Ollama's documentation says a request must set it to get any window but Ollama's own, so the adapter sends it. What the documentation says:
  - FAQ, "How can I specify the context window size?" (https://docs.ollama.com/faq): "By default, Ollama uses a context window size of 4096 tokens", changed on the server with `OLLAMA_CONTEXT_LENGTH` or in an API request with `"options": {"num_ctx": …}`.
  - Context length (https://docs.ollama.com/context-length): the default goes by VRAM, 4k under 24 GiB, 32k from 24 to 48 GiB, 256k above; agents and coding tools should have at least 64000 tokens; a larger window needs more memory; `ollama ps` shows the window a loaded model runs with.
  - API: `options.num_ctx` is the "Context length size (number of tokens)" (https://docs.ollama.com/api/chat); `/api/ps` reports a running model's `context_length` (https://docs.ollama.com/api/ps); the OpenAI-compatible API "does not have a way of setting the context size", only a Modelfile's `PARAMETER num_ctx` (https://docs.ollama.com/api/openai-compatibility). The Modelfile reference still gives 2048 as the default (https://docs.ollama.com/modelfile); every page puts it below a model's own length.
  - So the window the adapter reported, `<arch>.context_length` from `/api/show` (the model's own length, 40960 for qwen3), was not the one Ollama ran with: on most computers that was 4096, and what did not fit was dropped without an error while the session compacted only near the reported window.
- What it sends: `options.num_ctx` on every chat, set to the window the session is fitted to: the user's context limit for the model (GUI-036; `internal/engine/providers.go` passes the limits from `providers.yaml`), else a `num_ctx` in the model's Modelfile (`/api/show`'s `parameters`, which `Describe` now reports, held to the model's length as Ollama holds it), else the model's own length up to 32,768 tokens (`ollama.DefaultWindow`, the owner's choice on 2026-12-06), which is also the window reported; nothing when none is known. A model not yet described is described on its first chat, so every chat for a model sends the same number: Ollama reloads a model whose `num_ctx` changes ("runner options changed" in `reloadReason`, https://github.com/ollama/ollama/blob/main/server/sched.go). Checked by `TestChatsSendTheWindow` in the adapter and `TestOllamaRunsAModelWithItsWindow` in the engine (the model's length, then a limit set while the session runs). GUI-036 in `docs/REQUIREMENTS.md` says so.
- Left, or decided here:
  - A window costs memory. The helper first sent a model's full length; the owner chose a cap of 32,768 tokens instead (about 4 GB of cache for an 8B model, against about 16 GB at 128k), since a long model on a computer with little memory could run partly on the CPU or fail to load, where Ollama's own window would have stepped down after a failed load (it does that only for a window it chose, `reduceAutoNumCtxForLoadOOM` in the same file). A Modelfile's `num_ctx` above the cap holds, and the model's context limit in Freeloop sets any other, which Ollama then runs the model with. The window also overrides one set on the server with `OLLAMA_CONTEXT_LENGTH` or the Ollama app's slider. Not tried against a real Ollama.
  - 15 minutes is a judgement, not from Ollama's documentation: a large model loading from a slow disk, a long prompt read on a CPU, or a request waiting behind another session's call, all with nothing sent.
  - `/api/show` and `/api/tags` get the same first-byte allowance though they load nothing; one client keeps it simple, and the engine already gives a session's first `/api/show` 15 seconds.
  - After the first byte the 5 minutes hold. Whether Ollama holds back a long tool call's text until the call is whole, which a slow model could stretch past 5 minutes, was not checked.
