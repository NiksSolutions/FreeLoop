---
title: A cap on helpers working at once
status: open
type: afk
blockedBy: [136-starting-a-helper-asks]
prd: helper-sessions
---

## What
No more than a set number of a session's helpers work at once, 4 unless changed, and none starts while a budget holds its profile. The agent is told why a start was refused.

## Acceptance
- With the cap at 2, a third start while two work is refused, saying the cap and who works; after one settles it is accepted.
- `sessions.helpersAtOnce` in `config.yaml` sets it; Settings shows and changes it; a value below 1 is refused.
- A start whose profile a budget holds is refused with the budget's reason.
- A refused start asks nothing: the check comes before the card.

## Notes
- PRD decisions 9 and 16: helpers do not count against the queue's limit.
- Settings' words in English, German and Dutch.
