---
title: On Windows an argument that looks like a Unix path arrives as given
status: open
type: human
blockedBy: []
---

## What
Found on 2026-12-27 by reading, while arguments with braces were mended (SECURITY.md, "What Git Bash made of a command"; OQ-043, NFR-XPLAT-003). Not tried on Windows yet.

On Windows the app starts agents and MCP servers through Git Bash. When Git Bash starts a program that is not its own, it turns every argument that looks like a Unix path into a Windows one: MSYS2's documentation has `--dir=/foo` arrive as `--dir=C:/msys64/foo` (https://www.msys2.org/docs/filesystem-paths/). The app says that arguments arrive as given.

- **MCP servers written as `cmd /c npx -y <package>`** should be the common case: Claude Code's documentation says to write them so on Windows, and an import from there takes them over. `/c` would arrive as `C:/`, `cmd` would then wait for someone to type, and the server would never answer.
- A server's address such as `--path=/api` arrives as a folder of Git's.

## Acceptance
- On Windows an MCP server written as `cmd /c npx -y <package>` starts and lists its tools, and one with `--path=/api` gets that.
- What the agent itself runs in Git Bash is as before: a path such as `/c/Users/me/x.js` still reaches `node` as a Windows one.
- A test that runs on Windows in CI starts a program that is not Git Bash's own with such arguments, through `Exec` and through `Spawn`.

## Notes
- Try it on Windows first. Git Bash users write `cmd //c`, which should be how it has worked for anyone so far.
- `MSYS2_ARG_CONV_EXCL='*'` turns this off, but a variable set for the start stays with the program and all it starts, so an agent's own Git Bash would no longer convert anything. It could be set only where an argument would be changed, or for MCP servers alone, or a small program of the app's could start the server and take it away.
- `internal/environment/shellstart.go` is the one place.
