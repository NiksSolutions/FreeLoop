---
title: A protected path holds for sandboxed commands (1.0.1)
status: open
type: afk
blockedBy: []
prd: fixes-after-the-1-0-review
---

## What
A path the user protected, or any path deny rule, holds for a sandboxed shell command as it holds for the tools: the file itself, each spelling of an absolute path through a symlink, a name with glob characters, and a rename of the path or of a folder above it. Rules already in `rules.yaml` hold without being rewritten.

## Acceptance
- One table of rules and paths is run through the broker's path matching and through the compiled sandbox pattern, and the two agree on every row; it includes a single protected file, a protected folder, an absolute rule spelled through a symlink (`/tmp` and `/private/tmp`) and a folder named `app/[id]`.
- On a Mac, in a real `sandbox-exec` with the app's profile, `cat` of a protected file fails, and so does reading it after `mv` of the file's folder or of a folder above it.
- On Linux, CI's job shows the same for a single protected file in bubblewrap.
- A sandboxed `mv` of a folder that holds a protected path is refused; a folder that holds none still moves.

## Notes
- Fix the translation (`pathRegex`, `segmentRegex`, `DeniedPathPatterns` in `internal/permission`), not `ProtectRule`'s stored form. Fill the confinement's no-move patterns (as `.git` has, `docs/SECURITY.md` line 177) from denied paths and their parents inside the root, in `internal/engine/sandbox.go`.
- Windows has no native sandbox (OQ-044): nothing to show there.
- Update `docs/SECURITY.md` and SEC-022 / ENV-009 where they describe this.
