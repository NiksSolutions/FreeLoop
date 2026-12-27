# Vision

**Freeloop** is a free, open-source desktop app for macOS, Windows and Linux that puts your policy and your bill over every agent you run: Claude Code, Codex, Copilot CLI, Gemini CLI, OpenCode, Goose, Cortex Code, or its own built-in agent, which needs no vendor and runs on your own models. It is built for people who run many sessions at once.

## The problem

Coding agents have become a primary way software gets written, and the best ones tie you to one vendor's models, one vendor's agent loop and one vendor's idea of where code runs. Someone who runs five agent sessions across five repos juggles five terminal windows, or a vendor desktop app that only talks to that vendor's models. Switching to a cheaper model, a local model or a different agent loop means switching tools and re-learning everything: where skills live, how permissions work, how to see what changed, which session is waiting on you.

The pieces needed to fix this now exist as open protocols. The Agent Client Protocol (ACP) lets a host drive any agent. The Model Context Protocol (MCP) gives agents tools. Agent Skills define reusable instruction folders. `AGENTS.md` carries project rules. What is missing is a desktop app that puts them together for a person who runs many sessions in parallel and wants one place to see what needs attention.

## What Freeloop is

A host for coding agents: a desktop app for macOS, Windows and Linux that keeps your policy and your bill over every agent you run. The Mac app is in daily use; the Windows and Linux builds are newer and have run on Windows 11 and Ubuntu 24.04. In it you:

- put every agent under one permission policy: what an agent asks to do is decided by your modes and rules, and no file of a repository you have not trusted can loosen them ("How far the claim goes" below says what has been tested and where it ends);
- see one bill: tokens and estimated cost by agent, model and project;
- choose the agent: any external agent that speaks ACP, with presets for Claude Code, Gemini CLI, Codex CLI, Goose, OpenCode, Copilot CLI and Cortex Code, or the built-in agent, which needs no vendor: it is configured by declarative profiles and runs on models you bring through API keys or local runtimes (Anthropic, OpenAI, Google, OpenRouter, Ollama, LM Studio, llama.cpp, vLLM, any OpenAI-compatible endpoint);
- define the environment an agent runs in: a local folder, a native sandbox on a Mac and on Linux, a Docker container, or another machine over SSH, each with its own tools, permissions, env vars and secrets;
- install and author skills in the Agent Skills format and manage MCP servers once; MCP servers are handed to every harness, skills to the built-in agent and, of the external ones, to Claude Code so far;
- run all your sessions across all your repos from one window with one approval inbox, and follow them from a phone you paired.

Claude Code's workflow is the inspiration. Freeloop is not built on it: Freeloop is the host, and Claude Code is one of several external agents it runs, using your own subscription through Claude Code's own sign-in, which the app never touches. The built-in agent is the one that needs no vendor.

## Who it is for

- **Now: the author.** A heavy Claude Code user running several sessions in parallel across multiple repos, who wants model freedom, custom harnesses and a GUI designed for parallel work rather than for one conversation.
- **At v1: developers who already use a CLI coding agent** and want one GUI over several agents and models, including local ones, without giving up control over permissions and secrets.
- **Later, perhaps:** people running non-coding work agents. Nothing in the core assumes code, and nothing in the roadmap before v1 serves them.
- **Not for:** non-technical users who need a finished product rather than a tool; teams that need shared infrastructure, accounts or central audit; anyone who wants a hosted service.

### What is and is not unique (checked 2026-11-04)

Parallel sessions, worktrees, several agents in one window and your own models are common now: an October 2026 comparison lists eight desktop apps that run agents in parallel, and the ACP site lists many desktop clients. None of that is a reason to choose Freeloop.

What is left is one policy and one bill across agents. Each vendor has its own layers for its own agent:

| Agent | Who can loosen it | What holds above that |
|---|---|---|
| Claude Code | `.claude/settings.json` in a repository can allow commands | Managed settings, deployed by IT |
| Codex CLI | `.codex/config.toml`, once the folder is trusted | `requirements.toml`, for enterprises |
| Cursor | The project's `sandbox.json` takes priority over the user's when merged | Team and enterprise settings; not looked into |
| Zed with Codex | Codex's own config stays the source of truth for permissions | Each agent's own |
| Freeloop | Nothing in a repository the user has not trusted loosens it. In a trusted one the allow rules of Claude Code, Gemini CLI and OpenCode do not count either; Codex's rules and an agent's hooks there still do | The user's broker, for what every agent asks |

Not yet known: how Conductor, Superset and similar orchestrators handle this. The searches found nothing on them, so do not claim they cannot. AG2 and clai show the idea is not unheard of, with an approve-or-deny setting and reports of denials respectively.

**How far the claim goes.** `make verify-agents` runs the real agents on a stand-in model in a repository whose own config tells them to stop asking. Claude Code is tested with a `git push` and a control case that shows a push would get through: allow rules, a default bypass mode, local settings and hooks all left it to the user, after three fixes (review of 2026-11-05). Gemini CLI, Codex, Goose, OpenCode and Copilot CLI are tested with a file write, and each asked (Goose since 2026-11-22, when its build was pinned: 1.57.0, `scripts/agents.sha256`); Copilot CLI runs a repository's hooks itself, so in an untrusted project it does not start while there are any. Shell commands are tested in Goose too, and in Codex, OpenCode and Copilot CLI a deny and an allow rule held for one when tried once by hand on 2026-12-26; Gemini CLI does not name its commands where the rules look, so each of them asks (issue 183). Not shown yet: real models other than Claude Code's, in one earlier manual run. In Claude Code's auto mode, which the user chooses per session, the agent approves for itself; the app's deny rules hold there, tried with the real agent (2026-12-27, issue 186). What the settings of Claude Code, Gemini CLI and OpenCode allow, the user's or a trusted project's, they ask about here all the same, each tried with the real agent (2026-12-27, issue 182, OQ-073). What Codex's own rules allow it does without asking, and the policy page lists what else each agent does unasked. An approved shell command still runs as the user unless the environment is sandboxed, and only a sandbox holds against an agent that does not ask. Say "your policy decides what an agent asks to do", not "nothing runs without your policy", and the hard guarantee only with a sandbox.

### Open-source ACP desktop clients (found 2026-11-11, read 2026-11-12)

Six open-source desktop clients for ACP agents were found on 2026-11-11. On 2026-11-12 the front page of each one's repository or site was read, through a tool that fetches a page and answers questions about it. No code was read and none of them was run. Each line is what the project says of itself; "does not mention" means only that the page does not.

- **ACP UI** ([formulahendry/acp-ui](https://github.com/formulahendry/acp-ui), MIT): a client for ACP on Windows, macOS, Linux, Android and the web, with iOS from source. It lists "Approve or deny agent actions before execution". The page does not mention cost or tokens.
- **OneAgent** ([RaspberryCola/OneAgent](https://github.com/RaspberryCola/OneAgent), MIT): "A unified desktop & web workspace for multiple AI coding agents", for macOS 12 or later, Windows 10 or later and Linux. It lists a review of file writes and commands with allow once, allow always, reject once and reject always. The page does not mention cost or tokens.
- **Harnss** ([OpenSource03/harnss](https://github.com/OpenSource03/harnss), MIT): a desktop client for Claude Code, Codex and any other ACP agent, for macOS, Windows and Linux. It lists three permission levels: Ask First, Accept Edits and Allow All. The page does not mention cost or tokens.
- **Agentaps** ([cachix/agentaps](https://github.com/cachix/agentaps), Apache-2.0): "A universal GUI for coding harnesses", for Linux, macOS on Apple Silicon and Windows; it names Codex, Claude Code, Gemini CLI and OpenCode. The page does not mention permissions, cost or tokens.
- **Crafter Code** ([code.crafter.run](https://code.crafter.run/), which says MIT): "a desktop app for running multiple AI agents side by side", for macOS, with Claude Code and Gemini CLI supported, Codex CLI "Coming Soon" and any ACP-compatible agent. The site does not mention permissions or token use. Its repository was not read.
- **Acepe**: found, not read. The repository address the search gave, `github.com/flazouh/acepe`, answered "not found" on 2026-11-12.

## Where Freeloop is genuinely different

In one sentence: your policy and your bill over every agent you run. Every coding agent, vendor or local, runs under your permission policy and your accounting, and neither the agent nor the repository can loosen either, as far as "How far the claim goes" above says (direction of 2026-11-03). The five below are what that rests on.

1. **One approval inbox across sessions and repos.** None of the orchestrators looked at on 2026-11-04 did this; whether the ACP clients read on 2026-11-12 do was not checked. Every permission request from every harness lands in one queue with inline approve and a jump to context.
2. **Any model and any harness under one permission model.** The GUI never special-cases a harness. The built-in agent, which needs no vendor, and external ACP agents render the same, are approved the same and are logged the same, and their tokens and estimated cost are counted in one place.
3. **Environments are first-class.** Tools, secrets and permission policy belong to the environment, not the agent. A session runs in a folder, under a native sandbox on a Mac and on Linux, in a Docker container, or with its commands on another machine over SSH.
4. **Harness switching by profile, harness creation in any language.** Switching is a dropdown. Writing a new harness is a template that speaks ACP, in Python or Go or anything else, running out of process.
5. **Local-first and honest.** No telemetry, no account, no service of ours in between, no token tricks. Everything the app stores is a readable file or a SQLite database you can open.

## Principles

- **Protocols over products.** ACP, MCP, Agent Skills and `AGENTS.md` are the integration surface. Product-specific adapters are isolated and replaceable.
- **The GUI never special-cases a harness.** If a feature needs harness-specific UI, the harness interface is wrong.
- **Everything pluggable is a file or a process.** No in-process plugin loading. Profiles, skills, MCP servers, environments and harnesses are configured as files and run as processes.
- **Local-first.** Fully functional offline with a local model. Nothing phones home; the update check is off until you turn it on.
- **Safe by default, quiet when trusted.** Ask by default; rules make it quiet; bypass is explicit, visible and per session.
- **Readable state.** YAML config, JSONL transcripts, SQLite index, documented event schema.
- **Respect vendor boundaries.** Subscriptions are used only through unmodified vendor binaries doing their own sign-in.
- **Small core, additive milestones.** Interfaces land early with one implementation; new implementations never require a refactor of the GUI.
