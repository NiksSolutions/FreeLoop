---
title: A protected path holds for sandboxed commands (1.0.1)
status: done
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

## Done, 2026-12-05
- Linux, not as the third line asks: CI's Linux job does not run bubblewrap (its tests need `FREELOOP_SANDBOX_TEST=1` and user namespaces, `make linux-test-sandbox`). `TestAProtectedFileIsFound` runs in CI's job and checks what bubblewrap would hide and keep in place; `TestTheSandboxHidesAProtectedFile` runs in bubblewrap itself and was written on a Mac without being run.
- Left open as OQ-064: on a Mac, a rule with `**` before a name (`**/.env`) does not hold once a folder holding a match is moved to the command's temp folder. Protect path writes no such rule.
- 2026-12-06, found while trying the fix in the real sandbox: a deny rule on a name with an accented letter, or a `?` standing for one, did not hold on a Mac (Seatbelt reads a class byte by byte). Fixed in the same change, with rows in the table and cases in the real sandbox.
