---
title: A built-in session reaches a folder the user added
status: open
type: human
blockedBy: [093-a-session-settings-tab]
prd: session-settings
---

## What
In the Settings tab's Folders group, "Add a folder…" gives a session on the built-in agent, in a local environment, a second folder it reads and writes in as in its own; Remove takes it away. The transcript records each change, so the folders hold after a restart. Every added folder gets the floor the first has. Sessions in a sandboxed, Docker or SSH environment, and external agents, show why they cannot take one yet (issues 096, 099, 100).

## Acceptance
- With a folder added, the built-in agent's write there is decided by the mode as one in its own folder; a write into its `.git` or `.freeloop` is refused in bypass; a read of a secret-named file there asks; a read and a search there need no approval in accept-edits, as in the session's folder.
- Adding the app's data folder, a folder inside a never-readable place (`~/.ssh`), `/`, the home folder itself or the session's own folder is refused, saying why.
- After Remove, the next write there is refused as outside the session.
- Closing and opening the engine keeps the added folders (replayed from the transcript).
- The system prompt lists the folders; an added folder's `AGENTS.md` and `CLAUDE.md` are read only if that folder is a trusted project.
- Nothing but the app's own call adds a folder: no tool result, file in the project or `.freeloop/`, or restore.
- The Diff tab, checkpoints and `@` mentions stay with the session's folder and say so where they show.

## Notes
- `type: human`: this changes what the broker and the guard take as inside the session (one root becomes a list), the heart of SEC-005 and SEC-013; a person reviews it.
- ENV-011 in REQUIREMENTS.md ("More than one folder per session"). SEC-005, SEC-013 and SECURITY.md say "the session's folders" with the floor per folder; ARCHITECTURE.md's Environment section says how `Root` and `Contains` take the list.
- A new event (for example `folders_changed`) folded into the session row like tags; schemas/events.json gets it.
