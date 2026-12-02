---
title: A session's settings in one place, and more than one folder per session
status: open
---

## Problem

Once a session is made, what it was made with is hard to see and harder to change. Model, effort, mode, optimizer and workflow sit in the composer's row; rules in the Approvals tab; title and tags in the header; the panel's Info tab lists twenty facts and changes none, and leaves out effort, workflow, tags, MCP servers and skills. Profile and harness change only by "Continue with…". Environment, folder, worktree and an external agent's MCP servers and skills are fixed for the session's life, and nothing restarts an agent on purpose, so a change to its servers or skills never reaches it.

A session also reaches exactly one folder. Work that spans two repositories (an app and its library, a service and its client) means two sessions or an agent refused at every write into the second. Protected paths are a fixed list the user can see but not extend for one piece of work.

Found in the review (2026-12-02): a folder listed in an environment's `sandbox.write` gets only the instruction-file protection. Sandboxed shell commands, which run without asking in ask and accept-edits (OQ-028), can write that repository's `.git/hooks` and `.git/config`, and a planted hook runs the next time the user uses git there outside the app. The file tools refuse the same writes; the sandbox lets them through.

## Solution

**A Settings tab in the session panel, in place of Info,** in five groups:
- **Runs on:** harness and profile (each with "Continue with…"), provider, model and effort, the last two changeable here as beside the composer.
- **Permissions:** the mode, the session's rules, and the paths protected for it: the built-in floor shown locked with why, paths the user protected with a Remove.
- **Folders:** the session's folder and any added, with "Add a folder…" and, per added folder, Remove and "Remember for this project".
- **Tools:** environment, MCP servers and skills as the session has them, each a link to where it is edited; for an external agent, "Restart the agent when idle" once something changed since it started.
- **Details:** worktree, branch, base commit, ports, usage, IDs, as Info had them.

**Protect a path** adds a deny rule for that path with every tool, for this session or for all sessions. It holds in bypass, inside the sandbox and in search results, as deny rules already do.

**Add a folder** gives the session a second (third…) folder it may read and write in as in its own. Only the user's click in the app adds one; the transcript records it, so it holds after a restart. "Remember for this project" keeps the list in the app's own data for the project's next sessions, never in the repository.

**Restart the agent when idle** stops an external agent's process at the end of its turn; the next message starts it again and loads the session, as after the idle stop (OQ-053).

## User stories

- As someone mid-session, I want to see everything this session runs with in one place, so that I don't have to remember what I chose an hour ago.
- As someone mid-session, I want to change the model, effort or mode from that same place, so that I don't hunt for the control.
- As someone working on an app and its library, I want one session to edit both repositories, so that the agent can change the API and its caller together.
- As someone adding a folder, I want the second repository as protected as the first, so that widening a session does not open its `.git` or my keys.
- As someone who always works on the same pair, I want the project to remember the extra folder, so that I don't add it to every session.
- As someone handing a session a task near something sensitive, I want to protect a path for just this session, so that the agent cannot touch it even in bypass.
- As someone who changed an MCP server, I want a running external agent to pick it up, so that I don't have to start a new session.
- As someone whose environment lists extra writable folders, I want their `.git` protected from sandboxed commands, so that no hook gets planted behind my back.

## Decisions

1. **A Settings tab replaces Info** in the session panel; nothing moves out of the composer row, which stays the quick way.
2. **Profile and harness stay "Continue with…"** (the user, 2026-12-02). An external agent keeps its own memory of the conversation, so another harness cannot take over a transcript in place; a new session with the handoff summary is what works for every agent.
3. **Protecting a path is a deny rule** with every tool on that path, of session or global scope (the user, 2026-12-02); no second list of protected paths. The built-in floor is never removable and shown as such.
4. **Extra folders are per session, added only by the user's click in the app** (the user, 2026-12-02): a file, a repository's `.freeloop`, a restore or the agent cannot add one (SEC-010, SET-005), since adding one loosens. "Remember for this project" is optional and kept in the app's data folder, never in `.freeloop/`, which may only tighten.
5. **Every folder gets the floor the first one has:** its `.git` and `.freeloop` never written, secret-named files asking before a read, files acted on later protected in accept-edits and the sandbox; a folder equal to or inside a never-readable place or the app's data folder is refused. An added folder's `AGENTS.md`, `CLAUDE.md` and `.freeloop/` are read only if that folder is a trusted project of its own.
6. **When an added folder takes effect:** for the built-in agent and the macOS and Linux sandbox, at the next tool call or command, with no restart; for an external agent, when it next starts, which "Restart the agent when idle" brings about: the app passes the folders as ACP `additionalDirectories` where the agent declares that capability, and otherwise the agent reaches them only through the app's file requests; for Docker, the container is made again with a mount per folder at its next start; over SSH an added folder is refused, since the other machine holds one synced copy; on Windows as elsewhere, without the sandbox Windows does not have (OQ-044).
7. **Git stays with the session's own folder in this version** (the user, 2026-12-02): the Diff tab, checkpoints, rewind, pull requests, worktrees and `@` mentions cover the first folder only, and say so; per-folder git is later.
8. **The sandbox fix comes first and alone:** every folder the sandbox may write, the session's and `sandbox.write`'s, gets the `.git`, `.freeloop`, acted-on-later and nested-repository protections the session's folder has, on macOS and Linux.
9. **Requirement IDs:** the Settings tab is GUI-055, protecting a path from a session SEC-022, more than one folder per session ENV-011, restarting an agent SES-026; each slice adds its entry to REQUIREMENTS.md. The multi-folder model is OQ-063, closed with these decisions.
10. **Two bugs found on the way are fixed with the Settings tab:** an external agent's model shown stale after it is switched through the agent's options, and effort changes not reaching the sidebar.

## How it is tested

- **Engine, sandbox:** a sandboxed command cannot create or change `.git/hooks/*`, `.git/config` or `.freeloop/*` in a `sandbox.write` folder, and still writes ordinary files there (Seatbelt tests on macOS, bubblewrap tests on Linux).
- **Engine, folders:** with a folder added, the built-in agent's write there goes through the mode as one in its own folder, a write to its `.git` is refused in bypass, a read of a secret-named file there asks, and adding the data folder, a folder inside `~/.ssh` or `/` is refused; removing the folder refuses the next write; the folders survive closing and opening the engine; a remembered folder is added to the project's next session and not to another project's; nothing in `.freeloop/` adds a folder.
- **Engine, external agents:** with the reference agent, a folder added reaches `session/new` and `session/load` as `additionalDirectories` when the agent declares the capability and not otherwise, after "Restart the agent when idle"; a restart asked during a turn waits for its end.
- **Broker:** decisions for paths in an added folder are the same as for the session's folder, across every mode, and a deny rule on a path holds in bypass (exists; extended to added folders).
- **Frontend:** the Settings tab's model from the session as events fold it (external agents included), its groups and which controls each offers per harness, unit-tested over the view data; `make check-app` opens the tab, changes the mode and the effort from it, protects a path and removes it, adds a folder and removes it.

## Out of scope

- Changing a session's profile, harness, environment or worktree in place.
- Per-folder git: diff, checkpoints, rewind, pull requests and worktrees for an added folder.
- Adding folders over SSH, and a Windows sandbox (OQ-044).
- Removing or loosening anything in the built-in protected paths.
- A project's own files naming extra folders.

## Open questions

- How the Settings tab and an added folder look is to be tried in the app; nothing here fixes the layout beyond the five groups.
