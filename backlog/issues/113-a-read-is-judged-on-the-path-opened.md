---
title: A read is judged on the path that is opened (1.0.2)
status: open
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
