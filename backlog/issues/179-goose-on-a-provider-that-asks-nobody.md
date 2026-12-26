---
title: goose does not start on a provider that asks nobody
status: done
type: afk
blockedBy: []
---

## What
Found on 2026-12-26 at 44ed498, while goose's own tools were brought under the rules (issue 176; SEC-001, SEC-002, SEC-003). goose's provider can be another agent. Its `provider` setting offers them all, in the session's own menu too.
- **On Gemini CLI everything runs and nobody is asked.** goose 1.57.0 starts it with `--yolo` whatever mode the app sets. On a stand-in model goose made a file in ask, plan and bypass mode, each under a deny rule for that file and one for all commands. The session said nothing of it. This was in a folder Gemini CLI trusts; in another it stops with an error.
- **Cursor's agent is started with `--force`** (by reading, not tried).
- **Pi (`pi-acp`) asks nobody**, by its own documents: only an extension the user added to Pi can (not tried). goose sets no mode for it.
- **Codex's own program (`codex`) cannot ask there either.** It only reads, in Codex's sandbox. With `sandbox_mode = "workspace-write"` in the user's Codex settings that sandbox lets it write in the project in every mode but plan (Codex tells its model so; a write was not tried).

Plan mode, the deny rules and the protected paths promise something here that does not hold, and only the policy page and the help say so.

## Acceptance
As OQ-072 decided:
- With `gemini-cli`, `cursor-agent`, `pi-acp` or `codex` as goose's provider a message is not sent, in any mode, and the session says why and what to do. That goes for a provider from goose's settings and for one chosen in the menu while the session runs.
- After another provider is chosen in the menu, the next message is sent.
- An AFK run, a schedule and a helper session on such a goose stop with the same words.
- Which values of which setting an agent asks nobody on is said in its preset, not by its name in the code (HRN-001).
- `make verify-agents` starts the real goose on the real Gemini CLI and Codex and finds that nothing was changed.
- What warns of this now goes: `decidesItself` in goose's preset, goose's row in the help's page on agents and profiles and the bullet in its page on permissions (three languages), and the bullet in SECURITY.md.

## Notes
- That such a session takes no message is decided (OQ-072, 2026-12-26).
- The app knows the provider: goose sends its settings when a session starts and after each change, and `reportOptions` in `internal/harness/acp/acp.go` keeps them (`s.options`, the setting `provider`).
- A subagent can be given a provider of its own (`delegate` with `provider`). goose refuses Gemini CLI and Pi there and allows `cursor-agent` and `codex`. Such a call already counts as a command that is not named.
- With Claude Code, Codex through its adapter (`codex-acp`) or Copilot CLI as the provider, goose asks about each call (`TestGooseOnAnotherAgent`).

## Done
2026-12-26. goose does not start on the four, rather than starting and refusing the message: it names its provider in its answer to `session/new`, before any message. Once `goose configure` names another, the same session goes on, with a recap when it had been on one of the four.
- **The session's menu never offered goose's provider**, as this issue says above. It shows an agent's models and effort, and goose gives this setting no category (`harness.ParseOptions`). The provider changes in goose's own settings. An agent that changes to such a value by itself while it runs takes no message until it changes again.
- **goose's settings can give its subagents such a provider too** (`GOOSE_SUBAGENT_PROVIDER`). With a program in the place of Cursor's agent, one changed a file under a deny rule for commands. The call that starts a subagent now counts as a command it does not name while that is so.
- `make verify-agents` starts goose on each of the four. On Gemini CLI it also starts it without the preset's entry, and the file is changed in plan mode, with nobody asked.
