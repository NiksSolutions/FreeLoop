---
title: The Linux updater replaces only its own AppImage (1.0.1)
status: open
type: afk
blockedBy: []
prd: fixes-after-the-1-0-review
---

## What
On Linux, Update replaces an AppImage only when this copy runs from it. A copy installed from the `.deb`, or built from source, that merely inherited `APPIMAGE` from the program that started it is told to take the new package from the release's page.

## Acceptance
- With `APPIMAGE` set and the running program inside `APPDIR`, the kind is "appimage".
- With `APPIMAGE` set and the running program outside `APPDIR` (or `APPDIR` unset), the kind is the package message, and applying an update is refused without touching the file `APPIMAGE` names.

## Notes
- `internal/platform/linux/update.go`; keep the check a pure function over the three paths so a unit test covers it on any Linux. SET-008.
