---
title: Protect a path from the session's settings
status: done
type: afk
blockedBy: [093-a-session-settings-tab]
prd: session-settings
---

## What
Permissions in the session's Settings tab lists the paths protected for this session: the built-in ones, locked, with why, and those the user added, with Remove. "Protect a path…" takes a path, or a folder picked in the system's dialog, and a scope, this session or all sessions, and adds a deny rule with every tool on it.

## Acceptance
- A path protected for the session: a read, a write and a search there are refused in every mode, bypass included, and a sandboxed command cannot read or write it.
- Removing it lets the next call through as before.
- Protected for all sessions, it shows in Settings → Policy as a global rule and applies in another session.
- The built-in protected paths are listed and have no Remove.
- A path protected inside the project folder is written relative to it in the rule, as Allow always writes them.
- `make check-app` protects a path in a session, finds it in the list and removes it.

## Notes
- SEC-022 in REQUIREMENTS.md ("Protect a path from a session"): a deny rule of session or global scope with tool `*`, no second list (PRD decision 3). SEC-002 already holds deny over allow at every scope.
- Session rules are transcript events (`session_rule_changed`); global rules go to `rules.yaml` as the panel's Approvals tab adds them.

## Done
2026-12-02. `Engine.ProtectPath` saves `permission.ProtectRule`: deny, tool `*`, path `<path>/**`, which also matches the path itself, so one rule covers a file, a folder or what is not there yet; relative inside the session's folder, absolute outside, a name's own `*`, `?` and `[` escaped (not on Windows, where a backslash in a glob is a separator). A relative path is joined to the session's folder before it is resolved: resolving first read it from the app's working folder, which the sandbox test caught. The tab lists the user's protected paths (session and global deny rules with every tool on a path, `userProtected`), keeps them out of the session's rules list, and shows the built-in ones from `PolicyOverview` as the Policy page does. Tests check decisions through `CheckPolicy`: a real request in a session whose agent is not running waits for its hooks, which cannot run. A folder named `secret` reads as a secret-named file and asks on its own, so the tests use `notes` and `private`.
