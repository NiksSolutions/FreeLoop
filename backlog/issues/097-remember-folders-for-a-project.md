---
title: Remember added folders for a project
status: done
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

## Done
- The list is `Project.Folders`, a column of the project's row that only `Store.SetProjectFolders` writes, so saving the project's other settings keeps it; `Engine.RememberFolder` sets it from a session's Settings tab, where each added folder has "Remember for this project" and a remembered folder the session does not have is listed with Forget.
- `CreateSession` gives a new session its project's folders through `rememberedFor`, each checked as `AddFolder` checks it; one gone or under a never-readable place is left out with a notice, a session that cannot take folders gets a notice instead, and a helper takes none.
- The new-session form lists the project's remembered folders, "where the session can take them": the form does not know the session's agent and environment are ones that can.
