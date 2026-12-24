---
title: Try the check on a real project
status: open
type: human
blockedBy: [170-app-check-and-help-for-the-check]
prd: check-at-the-end
---

## What
An AFK run with a check on a real project with a real model, to see what the tests cannot: how often the check fails, how many rounds it takes, what they cost, and whether an agent changes a test to make it pass.

## Acceptance
- A run finishes at least three issues with a check, one of which failed it at least once.
- How many rounds it took and what they cost is written down.
- The changes are read for tests that were weakened or removed.
- Whether three rounds and 10 minutes should stay is decided, and written where it is decided.
- ROADMAP.md's line on what was not tried is changed to what was seen.

## Notes
- For a person: it needs a real account or key, and a look at the changes.
- Freeloop itself is a candidate: `make test` is slow enough to show whether the time limit is right.
