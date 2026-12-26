---
title: Goose's commands and file changes come under the rules for commands and paths
status: done
type: afk
blockedBy: []
---

## What
Found on 2026-12-26 at aad89d6, while deny rules for MCP tools were built (SEC-001, SEC-002, SEC-005), by running goose 1.57.0 on a stand-in model.
- **In bypass mode goose does what a deny rule forbids.** Its shell and its file tools come as calls of no particular kind (`other`), so the broker sees neither a command nor a path. Goose ran `touch` against `deny shell(touch *)`, changed `keep.txt` against `deny edit_file(keep.txt)`, and wrote `.git/hooks/pre-commit`, a protected path. A `deny acp:other` was held to, so the refusal itself works.
- **In the other modes each such call asks as an unknown tool does** (by reading, not tried). The card has the call's title and not the command or the change, no allow rule for a command applies, and what a deny rule forbids can be approved by hand.

## Acceptance
- Goose's `shell` is judged as a command and its `write` and `edit` as changes of the file they name: deny rules, allow rules, protected paths, the project's folders and the approval card treat them as they treat any other agent's.
- The three calls above are refused in every mode, and nothing is changed.
- A call that names its tool but not its command or path is treated as it is today.
- `make verify-agents` has goose try the three calls and looks at the files.
- What warns of this now is taken away: `decidesItself` in goose's preset, the line on goose in the help's page on permissions (three languages) and the bullet in SECURITY.md.

## Notes
- Goose marks each call: `_meta.goose.toolCall.toolName` is `shell` or `write`. The input is `{command}` for the one and `{path, content}` for the other. Read the mark and not the title, `shell · touch made.txt`, which the command's text is part of.
- `markedTool` in `internal/harness/acp/mcptool.go` reads the same mark for MCP tools. An MCP server's tool named `shell` has the server in its name and stays an MCP tool.
- Goose's own tools can come from other extensions than `developer`. Look at which ones run commands or change files.
- Read goose's documentation on whether it can use the client's files and terminals (`fs/*`, `terminal/*`). If it can, the environment's own checks hold as well.

## Done
- `goose.go` in `internal/harness/acp` lists what each of goose's own tools does and which part of its input names the file. The tool is read from the mark on the reported call and from the question's title, which goose writes itself; a subagent's question has the title alone. A path is judged as goose opens it (`environment.Opened`).
- goose never uses the client's files or terminals, so the environment's own checks do not reach it.
- Besides `developer`, two of its extensions run commands: Code Mode, whose script asks once whatever it calls, and `delegate`, which starts the programs of a recipe it names. Both count as a command that is not named, as in issue 079, and so does a subagent on another provider.
- goose can run another agent as its provider and then passes on that one's questions, with a title the agent's model may have written. goose's mark on the call names the provider, so such a call is taken for none of goose's own: it asks whatever the allow rules say, and bypass mode refuses it.
- Claude Code's own program as goose's provider ran commands in every mode, plan too, and nobody was asked: it took its mode from goose's settings. The preset now sets `GOOSE_MODE=approve`.
- A command or a path goose leaves out is not treated as before: the command is held back as any agent's is, and the file asks, or is refused in bypass mode, where a protected one would go unseen. goose 1.57.0 itself refuses such a call. The same goes for a file it names and not in full, such as a relative path of a subagent whose folder the app did not see (`Request.PathUnsaid`).
- goose runs a tool the user set to always allow in goose itself without a question. The policy page and the help say so now.
- Found on the way: goose runs the plugins of a project nobody trusted (issue 178), and on four of its providers it asks nobody (issue 179).
