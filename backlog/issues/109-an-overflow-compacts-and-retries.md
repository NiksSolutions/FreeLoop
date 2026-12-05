---
title: A context overflow compacts and retries (1.0.2)
status: open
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
