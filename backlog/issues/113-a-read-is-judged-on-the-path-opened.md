---
title: A read is judged on the path that is opened (1.0.2)
status: done
type: afk
blockedBy: []
prd: fixes-after-the-1-0-review
---

## What
A read, listing or search that the broker allowed as inside the project is refused or asked about when the file opened turns out to be outside it, as a write already is.

## Acceptance
- A file inside the project swapped for a link to a file outside between the check and the read is not returned without a new decision, for `read_file`, `list_dir`, `glob`, `grep` and ACP `fs/read_text_file`.
- A read the user allowed outside the project still works.
- Protected paths hold as before.

## Notes
- `internal/environment/local.go` (`read`, `openRead`, `ReadFile`, `walk`); `writeRefusal` is the model.

## Done, 2026-12-06
- Refused, not asked again within the call: the error names where the link leads, and a read of that path is one outside the project, which the broker asks about. Asking within the call would need each harness to handle the refusal; ACP needed no change to `acp.go`, which passes the path it had judged as the built-in tools do.
- The rule is the environment's, for every read named in the project, so the app's own reads by name (skills, the backlog, `.mcp.json`, nested instruction files) no longer follow a link out of the project either. A file the user attaches or restores a backup from that is itself a link is resolved first and read where it leads (`attach.go`, `backup.go`).
- `glob` and `grep` follow no link below the folder searched (they followed none found by listing before); `list_dir` opens the folder as `read_file` opens a file. `Stat` refuses a name in the project that leads out, but keeps a moment between its check and the system's stat, where a swap could show a size.
- Not covered, in `docs/SECURITY.md`: a hard link (no path check can see one); a read allowed outside the project, swapped there for a link since; a file in the project swapped for a link to a secret's file or a deny-ruled file in it.

