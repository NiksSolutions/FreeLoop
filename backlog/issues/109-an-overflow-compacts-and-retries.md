---
title: A context overflow compacts and retries (1.0.2)
status: done
type: afk
blockedBy: [102-compaction-always-ends]
prd: fixes-after-the-1-0-review
---

## What
When a provider refuses a request for its length, the built-in agent compacts and tries once more, also when the model's window is unknown. `/compact` works with no window.

## Acceptance
- Each adapter's context-length error maps to one neutral error in `internal/provider`.
- A scripted provider that answers with an overflow sees one compaction and one retry; with no window known the fit uses half the size of the history that failed.
- A second overflow fails the turn with a message naming the model's context limit in Settings.
- The size that overflowed is remembered for the model for the session, so the next compaction comes before it.
- `/compact` with no window fits by the same halving.
- No default window is guessed for an unknown model.

## Notes
- HRN-013's acceptance: a long session continues past the raw context limit.

## 2026-12-07
- Done, by the main session after the owner stopped the helper and then asked for it. `provider.ErrContextOverflow` is what an `HTTPError` that refuses a request for its length is, for `errors.Is` (`overflows` in `internal/provider/errors.go`, by status 400 or 413 and each API's words); each adapter's refusal reaches it, tested with that API's documented body: Anthropic, OpenAI-compatible (OpenAI, OpenRouter, vLLM, llama.cpp), the Responses API and Gemini. Ollama refuses none: it cuts a prompt to its window. The Responses adapter's errors had only the SDK's status line, as the SDK's text is that alone; they now carry the API's message and code.
- The loop (`loop` in `builtin.go`): on the error it records the context refused for the model (`overflowedAt`), compacts and makes the call once more; a refusal after that ends the turn with the provider's words and "Set the model's Context limit, in the right panel or the new-session form, to its real size". `effectiveWindow` is the model's window, or the size refused when that is smaller or no window is known, for the trigger and the compaction; `fitBudget` fits a summary request into summaryBudget of a known window, or half of what was refused, or on `/compact` with nothing known half of the history. No window is guessed.
- Tests: `TestContextOverflow` (the words, wrapped, and what is not one), `TestOverflowIsTheNeutralError` in each adapter, `TestAnOverflowCompactsAndRetries` (one compaction into half the size refused, the retry, the size remembered and compacted before, a known larger window giving way), `TestASecondOverflowEndsTheTurn`, `TestCompactWithNoWindowHalves`. The loop's tests fail with the retry turned off.
