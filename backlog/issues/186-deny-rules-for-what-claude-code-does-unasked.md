---
title: Freeloop's deny rules hold for what Claude Code does without asking
status: done
type: afk
blockedBy: []
---

## What
Found on 2026-12-27, while the user's own denials were passed on to Claude Code (issue 182; SEC-002, SEC-018). A deny rule in Freeloop holds only for what an agent asks about, and Claude Code asks nobody in its auto mode, about commands it knows to only read, or about a call that a hook of the user's or of a trusted project's allows. A deny rule handed to it as an administrator's (`managedSettings.permissions.deny`) does hold there. Tried with adapter 0.119.2 on a stand-in model, each once with the rule and once without:
- **In auto mode** `touch made.txt` ran, and with `Bash(touch:*)` denied it was refused.
- **With a hook that allows every call** the same.
- **`cat notes.txt`**, which it runs without asking in every mode, was refused with `Bash(cat:*)` denied.

So Freeloop's deny rules could go the same way as the user's own do now, and "your deny rules do not apply to it" would no longer be true of Claude Code.

## Acceptance
- With a deny rule in Freeloop for a command, a file or an MCP tool, the pinned Claude Code does not do it in auto mode, nor where a hook allows it, nor when it only reads. Rules of every scope that hold for the session count: global, the environment's, the profile's, a trusted project's and the session's own.
- A rule that Claude Code has no word for is not passed on in part. The policy page says which of the user's rules hold only where it asks.
- A deny rule added while the agent runs holds at once for what it asks about, as today, and for the rest once the agent starts again, which the session offers (as for MCP servers, SES-026).
- Whatever is refused this way shows in the session as refused by the rule, or the page says that such refusals are counted by Claude Code alone.
- "Would this be allowed?" for a session in auto mode says what holds there.
- `make verify-agents` tries the three cases above with rules written in Freeloop.
- SEC-002, SECURITY.md, the presets' notes and the help (three languages) say what then holds.

## Notes
- `internal/harness/acp/ownrules.go` builds what is handed over. `convertRule` in `internal/engine/claudeimport.go` turns Claude Code's rules into Freeloop's; this is the way back. A Freeloop rule on `edit_file` or `write_file` holds for both, and a shell rule sees through wrappers and the order of flags (`rm -rf *`), which Claude Code's rules may not: passing one on narrows nothing, since the broker goes on judging what is asked.
- Codex has hooks of its own that can refuse a call before it runs. Whether the app can give it one at its start (`CODEX_CONFIG`) was not tried. That would reach what `~/.codex/rules` allows, which nothing does today, and could be an issue of its own.

## Done
2026-12-27. Claude Code gets the deny rules as it starts, as described, and more: its reading of a rule is narrower than Freeloop's (`rm -rf *` misses `rm -fr x`, and `sh -c '...'` hides what it runs), so the hook that a token optimizer already used now has the app judge each command by its own rules. There a rule holds at once and a refusal is counted. In a container and in an untrusted project only the first half holds. SECURITY.md lists what is left; Codex was not looked at.
