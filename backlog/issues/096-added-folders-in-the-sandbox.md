---
title: Added folders in a sandboxed session
status: done
type: afk
blockedBy: [092-sandbox-write-folders-keep-git-protected, 095-a-session-reaches-an-added-folder]
prd: session-settings
---

## What
A session in "Local, sandboxed" on macOS and Linux takes added folders: its commands may write there from the next command on, with the same protections the session's folder has, and Remove closes it again for the next command.

## Acceptance
- After a folder is added, a sandboxed command writes an ordinary file there without a restart; after Remove, the next command cannot.
- A sandboxed command cannot write the added folder's `.git` config and hooks, `.freeloop` or files acted on later (the protections of issue 092).
- A folder the sandbox may not reach at all (a never-readable place) cannot be added, as in issue 095.

## Notes
- The sandbox rebuilds its confinement for each command (`Live`), so no restart is needed.
- ENV-009's accept line reads "cannot write outside the session's folders".

## Done
- `addedSandbox` in `internal/engine/sandbox.go` gives `Live` the session's added folders for each command: each written, with what `protectFolder` keeps as for a `sandbox.write` folder (issue 092), worked out again only when the list changes, since it asks git. The sandboxed environment's guard takes the folders too (`GuardFolders`).
- The environment now copies every list `Live` may add to before calling it; it copied four of the seven, so an addition to `Write`, `Protected`, `FolderPatterns`, `Repositories` or `NoMove` could have reached the base the next command started from.
- `TestSandboxWritesAnAddedFolderFromTheNextCommand` runs on the real Seatbelt; bubblewrap takes the same confinement, but no engine test runs it on Linux.
