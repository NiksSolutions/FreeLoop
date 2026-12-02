---
title: Folders the sandbox may write keep their .git protected
status: done
type: afk
blockedBy: []
prd: session-settings
---

## What
A folder an environment lists under `sandbox.write` is as protected from sandboxed commands as the session's own folder: its `.git` config and hooks, its `.freeloop`, the files acted on later and nested repositories cannot be written, while ordinary files there still can. Today only the instruction-file names are kept there, so a sandboxed command, which runs without asking in ask and accept-edits, can plant a git hook in that repository.

## Acceptance
- On macOS (Seatbelt) and Linux (bubblewrap), a sandboxed command cannot create or change `.git/hooks/<name>`, `.git/config` or `.freeloop/<file>` in a `sandbox.write` folder, nor a nested repository's `.git` below it, nor a bare repository's config and hooks there.
- The same command still creates and changes an ordinary file in that folder.
- The session's own folder keeps exactly the protections it has now (existing tests pass unchanged).
- A `sandbox.write` folder that is a git worktree has its common `.git` protected as the session's own worktree has.

## Notes
- The protections are built for the root only in the engine's sandbox setup (`sandboxProtected`, `gitProtected`, the nested-`.git`, `.freeloop` and bare-repository patterns); build them for every entry of `Confinement.Write` that is a folder the user named, not for scratch and cache folders.
- Linux's tests need a machine that allows unprivileged user namespaces (`FREELOOP_SANDBOX_TEST=1`, or the Ubuntu VM).
- SECURITY.md gets a line in the sandbox section and the fix's date; found in the review of 2026-12-02.

## Done
2026-12-02. `protectFolder` in `internal/engine/sandbox.go` gives the session's folder and each `sandbox.write` folder the same protections; a folder not made yet has its `.git` closed whole. A listed folder's nested-repository and bare-HEAD patterns go to the new `Confinement.FolderPatterns`, which spare `Confinement.Repositories` (each folder's own git directories), so a wide folder holding the session's repository keeps its commits; Seatbelt renders them with `require-not`, bubblewrap's walk skips them. Tests: `TestSandboxKeepsAWriteFoldersGitClosed`, `TestSandboxAWideWriteFolderKeepsTheSessionsCommits` (engine, real Seatbelt), `TestSeatbeltFolderPatternsSpareRepositories`, `TestFolderPatternsSpareRepositories` (Linux, the walk). Not run: bubblewrap itself, which needs a machine allowing user namespaces.
