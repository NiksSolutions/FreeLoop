---
title: "Providers: a split tool call, retries that do not happen, Gemini turns that end without a word"
status: open
type: afk
blockedBy: []
---

## What
From the review of 2026-12-23, at 5d890ad (PRV-004, PRV-010), each reproduced with a failing test unless said.
- **A tool call is split in two when a server's first index is not 0** (`internal/provider/openaicompat`): one half has a name and no arguments. Which servers count from 1 was not checked.
- **One 429 while the context is compacted ends the turn** (`internal/harness/builtin/compact.go`): the summary's call is not retried as others are. It also uses the session's first effort, not the current one, and a failed summary's tokens are not counted.
- **A rate limit sent inside a stream, and a stream cut off, are not retried** (`openaicompat`, `openairesponses`).
- **Gemini's malformed function call ends the turn with nothing said, and a blocked prompt is retried as a dropped connection** (`internal/provider/gemini`).
- **OpenAI's reasoning items are sent to a model without reasoning, or to another provider entry** after a switch (`openairesponses`). That the API refuses them was not verified.

## Acceptance
- Calls are gathered by the server's own index whatever it starts at, and one without a name is dropped with an error the model sees.
- Compaction retries as a turn does, on the current effort, and its tokens are counted.
- A limit or a cut inside a stream is retried when nothing of the answer was shown yet; otherwise the error says what happened.
- A malformed call and a blocked prompt each end the turn with a reason.
- Reasoning goes only to the entry and model it came from.
- Tests for each on recorded streams.
