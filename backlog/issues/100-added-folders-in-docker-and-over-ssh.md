---
title: Added folders in Docker, and refused over SSH
status: done
type: afk
blockedBy: [095-a-session-reaches-an-added-folder]
prd: session-settings
---

## What
A session in a Docker environment takes added folders: the container is made again at its next start with a mount per folder, each folder's `.git` config, hooks and `.freeloop` mounted read-only as the session's are. Over SSH, adding a folder is refused for good, saying the other machine holds one synced copy of the project.

## Acceptance
- After a folder is added and the container is made again, a command in it writes an ordinary file in the added folder and cannot write its `.git/config`, `.git/hooks` or `.freeloop`.
- The tab says the folder takes effect at the container's next start until it has.
- In an SSH environment "Add a folder…" is not offered, and the tab says why.

## Notes
- The container keeps its mounts for its life; making it again follows the same path as a changed environment.

## Done
- There was no path for a changed environment to make its container again, which the notes assumed: `Docker.Start` reused any container there was. A container now carries the label `freeloop.folders`, a digest of the session's added folders, and `Start` makes one with another label again, but only when it is not running, so a session working in it keeps its mounts until it stops; a container made before has no label and counts as made with none, so none is made again by this change alone.
- `dockerOptions` (split from `dockerEnv`) mounts each added folder at its own path, with its `.freeloop` and git's config and hooks read-only through `gitMounts`; the guard takes the folders (`GuardFolders`). `SessionFolders.NextStart` says the container there now has other folders, which the Settings tab shows.
- Over SSH the refusal says the other computer holds a synced copy of the session's folder alone, and "Add a folder…" is not offered.
- Tried on a real Docker daemon (Colima on a Mac): `TestDockerMakesTheContainerAgainForOtherFolders` and `TestDockerSessionTakesAnAddedFolder`. CI has no daemon, so there they skip; `TestADockerSessionMountsItsFolders` and `TestAContainerIsMadeAgainForOtherFolders` run everywhere.
