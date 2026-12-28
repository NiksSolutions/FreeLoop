---
title: "A model or effort changed while a session starts, and archives made by git"
status: done
type: afk
blockedBy: []
---

## What
From the review of 2026-12-23, at 5d890ad.
- **A model or an effort changed while a session starts does not reach its agent** (`SetModel` in `internal/engine/sessions.go`, `setEffort` in `options.go`; PRV-006): they look for a running session only, as the mode did until SEC-001's fix of 2026-12-23 (`setMode` and `takeMode` in `runtime.go`). The first turn runs on the old model while the header shows the new one. Read in the code, not reproduced.
- **An agent's archive with a pax global header is refused** (`untar` in `internal/environment/unpack.go`; HRN-015): `git archive` writes one, named `pax_global_header`, which is no file of the archive. Reproduced with a failing test.

## Acceptance
- A start takes the model and the effort its session has when it is ready.
- An archive made by `git archive` unpacks; the header writes nothing, and every other refusal stands (`FuzzUnpackStaysInItsFolder`).
- Tests for each.

## Done
Built 2026-12-28.
- `takeRow` (it was `takeMode`) has a start take the mode, the model and the effort of the session's row; `tellRunning` looks for the agent once more after a change is written. Reproduced first: the header named the new model, and the first turn went to the old one, with another provider's model to the wrong provider.
- A pax global header writes nothing and counts as a file, so an archive full of them is refused as before.
