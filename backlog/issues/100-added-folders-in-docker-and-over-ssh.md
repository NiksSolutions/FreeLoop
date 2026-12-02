---
title: Added folders in Docker, and refused over SSH
status: open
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
