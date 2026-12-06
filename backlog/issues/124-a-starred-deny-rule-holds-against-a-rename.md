---
title: A deny rule with `**` holds against a renamed folder in the Mac's sandbox (1.0.2)
status: open
type: afk
blockedBy: []
prd: fixes-after-the-1-0-review
---

## What
OQ-064, option (a), the owner's choice on 2026-12-06. A sandboxed command on a Mac cannot read a file a deny rule with `**` protects by first moving a folder above it: at each command's start, while such a rule exists, the project is searched for what the rule matches, as bubblewrap's walk does on Linux, and the folders above each match are kept in place, as issue 101 already does for rules without `**`.

## Acceptance
- With `**/.env` denied, `mv sub "$TMPDIR/sub" && cat "$TMPDIR/sub/.env"` in a sandboxed command on a Mac does not print the file, and moving a folder with no match below it still works.
- `src/**/keys/*` holds the same way for a file in `src/a/b/keys/`.
- The walk runs only while a deny rule with a `**` before a name exists, stops at the same limit of files as bubblewrap's, and says so when it stops there (the command still runs; what was not reached is not kept in place).
- A project with no such rule sees no walk and no change in how long a command takes to start.
- A file made after the command started is not covered, as OQ-064 says; SECURITY.md says so.

## Notes
- `DeniedPathMoves` and `sandboxSpellings` in `internal/permission/rules.go`, the Seatbelt profile in `internal/platform/darwin/seatbelt.go`, the Live hook in `internal/engine/sandbox.go`, and bubblewrap's walk in `internal/platform/linux/bubblewrap.go` for the limit and how it reports one. SEC-022.
- Close OQ-064 in `docs/OPEN_QUESTIONS.md` when done, and record the gap left in `docs/SECURITY.md`.
