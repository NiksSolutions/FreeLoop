---
title: "write_file without content empties the file, edit_file without new_string deletes the text"
status: done
type: afk
blockedBy: []
---

## What
From the review of 2026-12-23, at 5d890ad (HRN-002), reproduced with a failing test.
- **`write_file` with no `content` writes an empty file** (`internal/harness/builtin/tools.go`): the arguments' check asks for `path` only, so a model that leaves the field out, or whose call was cut off, empties the file. In accept-edits mode nobody is asked.
- **`edit_file` with no `new_string` deletes `old_string`**, the same way.

## Acceptance
- A call without the key is refused with an error the model can act on, and the file is untouched. An empty string given on purpose stays legal, for an empty file and for a deletion.
- Tests for both tools: key missing, key empty, key `null`.
