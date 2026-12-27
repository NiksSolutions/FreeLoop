# Freeloop

**Run any coding agent. Keep your rules and your bill.**

Freeloop is an open-source desktop app for macOS, Windows and Linux that puts your policy and your bill over every agent you run: Claude Code, Codex, Copilot CLI, Gemini CLI, OpenCode, Goose, or its own agent, which needs no vendor and runs on your own models. Apache-2.0.

- **Your rules sit above every agent.** A repository's config can tell an agent to stop asking. Until you trust the repository, that counts for nothing in Freeloop: Claude Code leaves a `.claude/settings.json` allowing `Bash(*)` alone and still asks you, and an agent that can't leave such files alone doesn't start. An agent that switches itself to a looser mode stays where you put it. Every session shows what your policy stopped. Try it with `scripts/policy-demo.sh`.
- **One honest bill across agents.** Tokens and estimated cost by agent, model and project, your account's limits, and a summary to share as a table or a picture. Vendors show only their own.

The limits: this decides what an agent asks to do. Claude Code, Gemini CLI and OpenCode ask about what their own settings allow, too; what Codex's own rules allow, and what Claude Code does in its auto mode, nobody is asked about. An approved shell command runs as you unless the environment is sandboxed, and only a sandbox or a container holds against an agent that does not ask. [docs/VISION.md](docs/VISION.md) says what has been tested with which agent, and [docs/SECURITY.md](docs/SECURITY.md) the rest.

Status: the latest release is 1.2.0 (2026-12-27), after 1.1.1 (2026-12-25), 1.1.0 (2026-12-21), 1.0.0 (2026-12-05) and its nine patches, 1.0.1 (2026-12-06), 1.0.2 and 1.0.3 (both 2026-12-07), 1.0.4 (2026-12-11), 1.0.5 (2026-12-12), 1.0.6 (2026-12-13), 1.0.7 (2026-12-14), 1.0.8 (2026-12-15) and 1.0.9 (2026-12-17); 1.0.0 was the first release after four betas, 0.1.0-beta.1 (2026-11-22) to 0.1.0-beta.4 (2026-12-04). What v1 lists is built and its definition of done is met; [docs/ROADMAP.md](docs/ROADMAP.md) says what each milestone covers and what comes after it. The Mac app is in daily use; the Windows and Linux builds are new: they have run on Windows 11 and Ubuntu 24.04, so expect rough edges there. The release files are not signed for Apple or Microsoft. The specification is in `docs/`.

## At a glance

Freeloop hosts the agents you already use, and its own agent runs on the models you bring.

![A host, not another agent: Freeloop at the centre, with the agents on an inner ring (the built-in agent, Claude Code, Codex CLI, Gemini CLI, Copilot CLI, OpenCode, Goose) and model providers on an outer ring (Anthropic, OpenAI, Google Gemini, OpenRouter, Ollama, LM Studio, llama.cpp, vLLM)](docs/images/slide-host.jpg)

One Go process. Nothing Freeloop runs for an agent happens without your policy: one permission broker decides each of those calls, and every file and command goes through one environment layer. What an external agent does in its own process is held by the sandbox, not the broker.

![How it works: the window talks to the engine's sessions; each session's harness (the built-in loop or an ACP client for external agents) sends every tool call through the permission broker, which hands it to the environment (local, sandbox, Docker or SSH); providers reach your models; the store writes every event to disk before it is shown](docs/images/slide-architecture.jpg)

Rules come from five scopes, and a deny at any of them wins, even in bypass mode, which has to be allowed in Settings first. A project can tighten your rules, never loosen them.

![Five scopes, deny always wins: session, project, profile, environment and global rules drawn as stacked layers with a deny passing through all of them, and the modes ask, accept edits, plan and bypass](docs/images/slide-rules.jpg)

Each session picks its agent. A vendor's agent runs as the vendor's own program and signs in by itself; Freeloop never sees the login.

![Switching agents is a dropdown: the new-session form listing the built-in agent, Claude Code, Codex CLI, Gemini CLI, Copilot CLI, OpenCode, Goose and your own agent from a YAML preset](docs/images/slide-agents.jpg)

Tokens and estimated cost for every agent on one page. The numbers in this picture are examples.

![One honest bill: a bar chart of estimated cost by agent for a week, with example numbers, beside the views it comes with: by agent, model and project, your accounts' limits, what each commit and workflow run cost](docs/images/slide-bill.jpg)

## What it does

- **Your models.** The built-in agent is the one that needs no vendor. It runs on providers you add: Anthropic, OpenAI, Google Gemini, Ollama and OpenAI-compatible endpoints (OpenRouter, LM Studio, llama.cpp, vLLM). API keys go to the system's keychain (the macOS Keychain, Windows Credential Manager or the Secret Service on Linux), never into files.
- **Switchable harnesses.** Besides the built-in agent, any agent that speaks the Agent Client Protocol runs as a harness from a preset. Six presets ship: Claude Code, Gemini CLI, Codex CLI, Goose, OpenCode and Copilot CLI. The Claude Code one runs the unmodified Claude Code through its ACP adapter and signs in by itself; Freeloop never sees or stores its login.
- **Profiles.** A profile sets a session's harness, model, tools, prompt, permission rules, skills, MCP servers and slash commands, as a YAML file.
- **Skills and MCP.** Agent Skills (`SKILL.md`) load unchanged, from the app's store or a trusted project. MCP servers run over stdio or Streamable HTTP after you approve exactly what they run. Both can be imported from Claude Code.
- **One permission chokepoint.** Nothing Freeloop runs for an agent happens without your policy, which one broker applies: modes (ask, accept edits, plan, bypass), rules at global, environment, profile, project and session scope where deny always wins, and protected paths that are never touched. What an external agent does in its own process is held by the sandbox, not the broker.
- **Many sessions.** A sidebar by project, an attention view that answers every waiting approval in one place, notifications (and a dock badge on a Mac), a diff and commit panel per session, and an optional git worktree per session so sessions on one repository never edit the same checkout, merged back from the panel.
- **A sandbox.** On a Mac and on Linux, the "Local, sandboxed" environment runs commands under the macOS sandbox or bubblewrap: they write only in the project and read little outside it, so the built-in agent's commands run without asking while deny rules still win. Windows has no sandbox yet; use a Docker environment there.
- **Containers.** A Docker environment runs each session's commands and agents in its own container, from an image or the project's devcontainer.json, with only the project folder shared (Docker Desktop, or Colima and the docker CLI).
- **From your phone.** Off until you turn it on. The app then answers on 127.0.0.1, and you make it reachable over your own Tailscale network; there is no relay and no account. A phone you paired follows sessions, sends a message, stops a turn, and allows or denies a request once.
- **Another machine.** An SSH environment runs the built-in agent's commands on a machine you choose, in a working copy kept in sync with the project on your computer. That machine is not trusted: secrets stay here, only regular files come back, and settings your computer or an agent would act on do not.
- **Workflows.** A workflow gives a session a slash command per stage. The built-in one goes from a brief to a design, a PRD and issues in the project's `backlog/` folder, then works the unattended issues one after another in a worktree, has a second agent review each, and lists it for you to check. The Board shows each project's issues as they move. A model set plans on a large model, hands the issues to a smaller one, and shows what each issue and run cost.
- **A check of the work.** Give a project a command such as `make test`, and Freeloop runs it when an agent ends a turn in which files changed. A failure goes back to the agent, up to three times, and an unattended issue is done only once the check passes.
- **Your language.** The interface in English, German or Dutch, and dictation into the message box through a speech model that runs on your computer.
- **Projects you trust.** A project's `AGENTS.md`, `.freeloop/` settings and git status are used only after you trust it; its own settings can tighten permissions, never loosen them.

## Install

### Download a release

Releases are on the repository's Releases page; the latest is 1.2.0. The update check offers each release that is not a beta and installs it in place when you ask; or install it from there over the one you have. A beta takes it from the page: releases from 1.0.1 on are signed with a key the betas do not carry, so a beta refuses to install them in place. Download the file for your system, `SHA256SUMS` and `SHA256SUMS.sig` into one folder, keeping their names, and check the download before opening it. In that folder, the checksum:

```sh
shasum -a 256 -c SHA256SUMS --ignore-missing   # macOS
sha256sum -c SHA256SUMS --ignore-missing       # Linux, or Git Bash on Windows
```

That shows the file is the one the list names, but the list came from the same page, so it does not show who made it. The list is signed with the project's key. To check that signature you need Go and the source at the release's tag, whose `freeloop-sign` carries the project's public key; give it the release's version and the folder you downloaded into:

```sh
git clone https://github.com/NiksSolutions/FreeLoop.git
cd FreeLoop
git checkout v<version>
go run ./cmd/freeloop-sign verify -version <version> -dir <download folder> -ignore-missing
```

It checks the signature over the whole list, then each listed file the folder holds, and names the files it checked and the ones that are not there; it fails if a file differs, or if none of the listed files is there (as when one was saved under another name). The tool at 0.1.0-beta.1's tag does not have `-ignore-missing` yet: for that release, skip the `git checkout` and run it from `main`, which carries the same key. A copy of Freeloop checks the same signature before it updates itself: Settings → Network, once you turn the update check on. The files are not yet signed for Apple or Microsoft, so your system warns about a downloaded one the first time.

- **macOS:** `Freeloop.dmg`. Open it and drag Freeloop to Applications. macOS blocks it the first time: try to open it, then choose Open Anyway in System Settings, under Privacy & Security. The Keychain asks again after each update, because the signature changes with every build. Needs a Mac with Apple Silicon (M1 or later) and macOS 14 or later; there is no Intel build.
- **Windows:** `Freeloop-<version>-windows-<arch>-setup.exe` installs Freeloop for your user alone, without administrator rights; the `-portable.zip` runs from any folder. Take `amd64` for most PCs and `arm64` for ARM ones. If SmartScreen stops it, choose More info, then Run anyway. Needs Windows 10 version 1809 or later with the Microsoft Edge WebView2 Runtime, which Windows 11 includes and the installer offers otherwise, and [Git for Windows](https://git-scm.com), since commands, hooks and the terminal run through Git Bash.
- **Linux:** `Freeloop-<version>-linux-<arch>.AppImage`, which carries its own WebKitGTK (the source of the libraries it carries is beside it, `…-linux-<arch>-sources.tar`), or the `.deb` for Debian and Ubuntu, which depends on GTK 3 and WebKitGTK 4.1 and recommends bubblewrap, passt and git; `amd64` or `arm64`. Saving a key needs a running Secret Service, such as GNOME Keyring or KWallet. In the sandbox, the Run button and a worktree's setup and archive commands need passt for the network; without it they are refused and say so (Ubuntu 22.04 has no package for it). On Ubuntu 24.04 and later, AppArmor withholds the user namespaces that bubblewrap and passt's pasta need, so a sandboxed session says the sandbox would not start until each has an AppArmor profile: the steps are in the app's help under Troubleshooting, "The sandbox won't start on Linux" ([frontend/src/help/troubleshooting.md](frontend/src/help/troubleshooting.md#the-sandbox-wont-start-on-linux)).

### Build from source

On a Mac with Apple Silicon and macOS 14 or later. You need Go, Node.js with npm, the Xcode command line tools, and cmake for voice input's speech program; `make install` and `make package` offer to run `brew install cmake` for you if it is missing (`FREELOOP_INSTALL_CMAKE=1` says yes without asking).

```sh
make tools     # once: install the pinned wails3 CLI
make package   # build bin/Freeloop.app, signed ad hoc
make dmg       # optional: bin/Freeloop.dmg with the app and a link to Applications
```

Move `bin/Freeloop.app` to Applications, or open the DMG and drag it there. A build you made yourself opens normally.

To always open the current build, use `make install` instead of `make package`, from a terminal and not from inside Freeloop. It quits Freeloop, rebuilds it from the commit you have checked out, and leaves that as the only copy: the old one and any other Freeloop it finds go to the Trash. `make install INSTALL_DIR=~/Applications` puts the new one there. Settings → Data → "This build" says the version and the commit the running app was made from (`+dirty` if the files had uncommitted changes), so you can compare two computers; the same line starts a problem report, and `defaults read /path/to/Freeloop.app/Contents/Info FreeloopCommit` says it for a bundle on disk. A computer that updates by `git pull` needs `make install` after each pull, and has to quit the old app first, since opening an app that is already running only brings it forward.

For Windows, `make windows-exe` builds `bin/windows-amd64/Freeloop.exe` and `bin/windows-arm64/Freeloop.exe` on any computer, since that build is pure Go; `make windows` adds the installers and portable zips and needs NSIS (`makensis`) and `zip`. For Linux, `make linux-package` builds the AppImage and the `.deb` in Docker, for Docker's own architecture. [docs/DEVELOPING.md](docs/DEVELOPING.md#build-and-test) has the details.

## First run

Want to see it first? "Try it with a demo" on the first-run screen, or "Try the demo" in the command palette later, runs a scripted agent in a scratch project with no key and no network. In one turn you see a read allowed, a write and a secret file asked about, a `git push` refused by a rule and a git hook refused as a protected path. "Remove demo" deletes it all.

1. **Add a provider.** The guide opens on a fresh install: pick a kind (Anthropic, OpenAI, OpenRouter, Ollama…), paste an API key or a local URL, and test it. If you only want Claude Code, skip this: it brings its own model access, and needs Node.js, which Freeloop downloads for it when your computer has none new enough, and one sign-in, which the session offers when Claude Code asks.
2. **Import from Claude Code (optional).** MCP servers, permission rules and skills are listed with where each goes; nothing is written back to Claude Code's files. Existing sessions can be imported later from the same page, and continue here: the agent copies each one, so the original stays as it is.
3. **Choose a project** and decide whether to trust it.
4. **Start a session** and describe a task. Approvals appear in the conversation and in "Needs attention"; Y, A and N answer them.

## Where things live

Everything is in one folder, readable and editable by hand; edits are picked up within a second. It is `~/Library/Application Support/freeloop/` on a Mac, `%AppData%\freeloop\` on Windows, and `~/.config/freeloop/` on Linux (or under `$XDG_CONFIG_HOME`).

| File | Holds |
|---|---|
| `config.yaml` | settings, defaults and model sets |
| `providers.yaml` | providers (keys are keychain references) |
| `profiles/*.yaml` | profiles |
| `environments/*.yaml` | environments: variables, secrets as references, rules |
| `rules.yaml` | global permission rules |
| `mcp.yaml` | MCP servers |
| `presets/harnesses/*.yaml` | external agents |
| `workflows/*.yaml` | workflows of your own |
| `optimizers/*.yaml` | token optimizers of your own |
| `colors.json` | custom colors |
| `styles/*.json` | saved styles: fonts and colors under a name |
| `logs/freeloop.log` | the app's log, which stays on your computer; Settings → Data shows it |
| `skills/` | the skill store |
| `sessions/<id>/events.jsonl` | each session's transcript |

A project can add `.freeloop/rules.yaml` (deny rules) and `.freeloop/profiles/`, read once the project is trusted. Set `FREELOOP_HOME` to use another folder.

Freeloop has no telemetry. It connects to the providers, MCP servers and agents you configure, and to nine things only if you use them: the update check you can turn on in Settings and the release it downloads when you click to update (GitHub), a token optimizer's pinned download when you click it (GitHub), voice input's speech model when you download it (Hugging Face, and whisper.cpp from GitHub on Windows and Linux), Node.js for the agents that need it when you click Install Node.js (nodejs.org), Git for Windows when you click to install it on a Windows that has none (GitHub), the npm registry, from which `npx` fetches an agent's package at the version its preset pins when a session with that agent starts, the MCP registry when you browse it, a public price list when you click Update prices (GitHub), and the push service of a paired phone that turned notifications on (Apple, Google or Mozilla), which gets only a message encrypted for that phone. [docs/SECURITY.md](docs/SECURITY.md) describes the threat model and the limits you should know, among them that the local environment is not a sandbox.

## Develop

```sh
make dev       # run with live reload; adds a scripted demo provider
make test      # Go tests with the race detector, then frontend tests
make lint      # formatting, vet, architecture boundaries, TypeScript
```

Start with [docs/DEVELOPING.md](docs/DEVELOPING.md) for how the code fits together and how to extend it, [CLAUDE.md](CLAUDE.md) for the rules the code follows, then [docs/ARCHITECTURE.md](docs/ARCHITECTURE.md). Contributions: see [CONTRIBUTING.md](CONTRIBUTING.md). Other companies' and projects' names and logos: [TRADEMARKS.md](TRADEMARKS.md).
