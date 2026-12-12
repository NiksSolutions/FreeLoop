---
title: The built-in agent starts helpers in the background and waits for them
status: done
type: afk
blockedBy: []
prd: helper-sessions
---

## What
The built-in agent can start a helper, go on working or start another, and wait for their answers. The session's panel lists its helpers with each one's state and a link to it.

## Acceptance
- A session starts two helpers and both work at the same time; each start returns the helper's ID before the helper's turn ends.
- A wait for named helpers returns when all of them have settled, a wait for any returns when one has; settled is turn ended, failed, or waiting for the user. Each comes back with its state and its answer, capped in length.
- A wait returns at its timeout saying who still works.
- A helper's agent is not stopped when it answers.
- `task` still works: it starts a helper and waits for it, and returns what it returned before.
- A helper has no helper tools.
- The parent's transcript records a helper's start and its settling as events, checked against the schema.
- The panel's list folds from those events: each helper's name, state and session (frontend test).
- Stopping the parent's turn while it waits ends the wait and leaves the helpers working.

## Notes
- PRD decisions 1, 5 (the engine's side and the built-in tools only), 10 and 11.
- The service is the engine's; the harness interface for subagents grows to carry it. Tools `start_helper` and `wait_helpers`.
- A new event type: follow DEVELOPING.md's steps for one.
- Titles say "Helper: ..."; the sidebar's nesting and the child's header exist. Words in English, German and Dutch.
- No approval card yet (issue 136) and the parent's own profile only (issue 137).
- The last line differs from `task` today, which stops the child with the parent's turn; `task` keeps doing so.

## Done
- A helper's state comes from its saved events (`turn_started`, `turn_ended`, `session_status`), not from asking its runtime, which is still busy for a moment after the turn's end is saved. Waiting is the status `waiting_permission`, which a form sets too.
- A wait for any returns for a settled helper only once: the service remembers, while the app runs, which settled states a wait already gave the agent. Issue 139 makes that last across a restart.
- An archived helper is left out of the list and the waits.
- The answer is read as `task` reads it, capped at 20,000 characters.
- Titles are "Helper: ..." for `task` too; the sidebar strips either prefix, for sessions made before.
- The Helpers tab was not looked at in the running app: nothing in the demo starts a helper until issue 143 gives the app check a step. Its list is tested as a fold.
