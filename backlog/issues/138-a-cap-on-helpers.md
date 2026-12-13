---
title: A cap on helpers working at once
status: done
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

## Done
- `sessions.helpersAtOnce` is a pointer in `config.Sessions`, so a file's 0 is told from no setting: 1 to 20 is taken, anything else is a problem in the file and refused on save, and 4 holds (`HelpersAtOnceLimit`).
- It is on Settings → Network beside the idle agents' setting, and saves itself as that page's other settings do.
- `helperRoom` counts the helpers whose state is working; one waiting for the user does not count. It runs before the card, so a refused start asks nothing; it is not run again after the answer, so two starts asked at the same moment could both pass it.
- A budget whose spend cannot be read holds a helper's start on a profile it covers, as it holds a queued task.
- `make check-app` was run on a port of its own (`APPCHECK_PORT`), since another session was running it from the main checkout on the default port, which this morning's failures may have come from.
