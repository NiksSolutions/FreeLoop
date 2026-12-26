---
title: goose runs the plugins of a project nobody trusted
status: done
type: afk
blockedBy: []
---

## What
Found on 2026-12-26 at 44ed498, while goose's own tools were brought under the rules (issue 176; SEC-006), by running goose 1.57.0 on a stand-in model, in ask mode, in a project that was not trusted.
- **goose turns on every plugin it finds in a project's `.agents/plugins`.** A plugin's `hooks/hooks.json` ran its commands as the session started and at the first message, and a plugin's `.mcp.json` started its program. Nobody was asked, and the session says nothing of it.
- **Cloning such a repository and sending one message is enough**, which SEC-006 is there to prevent. Copilot CLI and Cortex Code do not start in an untrusted project while it has hooks for them (`repoHooks` in their presets). goose's preset names none.
- **The trust prompt does not list them** (by reading, not tried), so whoever trusts the project does not see what may then run.

## Acceptance
- goose does not start in an untrusted project that has a folder in `.agents/plugins`, and the message names the folder, as Copilot CLI's names its hooks. A link to a folder counts, and so does a folder the app cannot read.
- Where the user trusted the project goose starts as today, and the trust prompt named each plugin, with the events its hooks are for.
- A project with skills or agents in `.agents` and no plugin is no reason to refuse.
- `make verify-agents` starts the real goose in a repository with such plugins and looks at what they were to write.
- What warns of this now says what is still true: `decidesItself` in goose's preset, goose's row in the help's page on agents and profiles (three languages) and the bullet in SECURITY.md.

## Notes
- `repoHooks` in `internal/harness/acp/acp.go` reads the JSON files directly in a folder, or a settings file's `hooks`. A plugin's lie deeper, and its manifest (`plugin.json`, `.plugin/plugin.json` or `.goose-plugin/plugin.json`) can hold servers itself or name another file for them. So let the folder count, whatever is in it.
- goose reads the hooks from the folder it is started in and the servers from the session's folder. In the app the two are the same.
- goose can be started with plugins turned off: the variable `PLUGINS` with `{"<the plugin's folder>": {"enabled": false}}` stopped both here. But it takes the place of the user's own list in goose's settings, and a path goose spells another way is not matched. Not starting is the safer answer.
- An agent that writes a plugin is asked about it in accept-edits mode already, since `.agents` is among the files acted on later (`ActedOnLater`).

## Done
2026-12-26. goose's preset names `.agents/plugins/*` in a new setting, `repoRuns`: what else in a project an agent acts on by itself, besides its hooks. While an untrusted project has any the agent does not start, and the trust prompt lists the same places (`internal/harness/acp/project.go` is behind both). `TestAgentsRunNothingOfAnUntrustedProject` starts the pinned goose in such a repository; without the preset's entry its hooks and its server ran.
- The prompt now also names a hook file whose events the app cannot read. It kept Copilot CLI from starting, and nothing said why trusting the project mattered.
