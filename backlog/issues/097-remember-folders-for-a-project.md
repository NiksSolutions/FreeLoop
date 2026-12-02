---
title: Remember added folders for a project
status: open
type: afk
blockedBy: [095-a-session-reaches-an-added-folder]
prd: session-settings
---

## What
Each added folder has "Remember for this project". The project's next sessions start with the remembered folders, and the new-session form says so. The list lives in the app's own data, never in the repository.

## Acceptance
- A folder remembered for project A is added to A's next session, and not to project B's.
- Forgetting it stops the next session getting it; sessions running keep theirs.
- Nothing in the project folder or `.freeloop/` is written or read for it.
- A remembered folder that no longer exists, or that now falls under a never-readable place, is left out with a note in the new session.

## Notes
- On the project row, like its default profile and environment (PRD decision 4).
