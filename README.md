# FreeLoop

**All your coding agents, in one app.**

![Meet FreeLoop: four agents side by side in one window, Claude Code, Codex, Gemini CLI and one on a local model](docs/images/slide-meet.webp)

Run Claude Code, Codex, Gemini CLI and others side by side, or a model on your own laptop. You set the rules once, and see what all of it costs. FreeLoop is free and open source, for macOS, Windows and Linux.

**[Download the latest release](https://github.com/NiksSolutions/FreeLoop/releases/latest)**, then see [Install](#install) for how to open it.

## What you get

<table>
<tr>
<td width="55%"><img src="docs/images/slide-agents.webp" alt="Bring the agents you already use: Claude Code, Codex, Gemini CLI, Copilot CLI, OpenCode, goose, Cortex Code"></td>
<td><b>Your agents.</b> Each runs as its vendor's own program and signs in by itself; FreeLoop never sees the login. FreeLoop's own agent needs no vendor: give it an API key, or a local model through Ollama or LM Studio.</td>
</tr>
<tr>
<td><img src="docs/images/slide-parallel.webp" alt="Do four things at once: four agents, each on its own branch of the same project"></td>
<td><b>Side by side.</b> Up to four sessions on screen, and as many as you like behind them. Each can have its own git worktree. You review the changes and merge them in the app.</td>
</tr>
<tr>
<td><img src="docs/images/slide-attention.webp" alt="See who needs you: the list of waiting requests, each with Allow once, Allow always and Deny"></td>
<td><b>One list of questions.</b> Whichever agent asks, you answer in the same place: Y allows, N denies. A notification tells you when one is waiting.</td>
</tr>
<tr>
<td><img src="docs/images/slide-rules.webp" alt="Say no once: git push --force, denied by your rule"></td>
<td><b>Your rules.</b> Allow, ask or deny, for every agent. A deny always wins, and a repository can make your rules stricter but never looser. <a href="#what-the-rules-cannot-do">What they cannot do</a> is below.</td>
</tr>
<tr>
<td><img src="docs/images/slide-backlog.webp" alt="Then go to lunch: a list of five tasks, all done"></td>
<td><b>Work while you're away.</b> Agents take the issues in your project's backlog one after another, or several at once. A second agent reviews each, your own tests can check it, and you have the last look.</td>
</tr>
<tr>
<td><img src="docs/images/slide-phone.webp" alt="Or answer from the sofa: the phone app with three waiting requests"></td>
<td><b>Your phone.</b> Follow sessions, answer requests and send messages over your own Tailscale network. Nothing passes through a server of ours.</td>
</tr>
<tr>
<td><img src="docs/images/slide-bill.webp" alt="Know what it all costs: a bar for each agent, with example numbers"></td>
<td><b>One bill.</b> Tokens and estimated cost by agent, model, project and commit, beside your accounts' limits. The numbers in the picture are examples.</td>
</tr>
</table>

There is more: a sandbox for any agent, Docker and SSH environments, skills and MCP servers, profiles, schedules, and dictation that stays on your computer. The app speaks English, German and Dutch. Its [help pages](frontend/src/help) explain each part.

The pictures come from [the presentation](presentation/freeloop.html); download the file and open it in a browser.

## Install

### Download a release

Take the file for your system from the [latest release](https://github.com/NiksSolutions/FreeLoop/releases/latest). The files are not signed for Apple or Microsoft, so your system warns you the first time.

- **macOS 14 or later, Apple Silicon:** open `Freeloop.dmg` and drag FreeLoop to Applications. Try to open it, then choose **Open Anyway** in System Settings → Privacy & Security.
- **Windows 10 (1809) or later:** run the `-setup.exe`, `amd64` for most PCs. If SmartScreen stops it, choose **More info**, then **Run anyway**. FreeLoop needs Git for Windows and offers to install it.
- **Linux:** make the `.AppImage` executable and run it, or install the `.deb` on Debian and Ubuntu. If the sandbox won't start, [these steps](frontend/src/help/troubleshooting.md#the-sandbox-wont-start-on-linux) help.

The Mac app is in daily use. The Windows and Linux builds are newer, so expect rough edges there.

<details>
<summary>Check that your download is genuine</summary>

Put the file, `SHA256SUMS` and `SHA256SUMS.sig` in one folder, keeping their names. In that folder, check that the file is the one on the list:

```sh
shasum -a 256 -c SHA256SUMS --ignore-missing   # macOS
sha256sum -c SHA256SUMS --ignore-missing       # Linux, or Git Bash on Windows
```

To check that the list itself comes from this project, verify its signature. This needs Go:

```sh
git clone https://github.com/NiksSolutions/FreeLoop.git
cd FreeLoop
git checkout v<version>
go run ./cmd/freeloop-sign verify -version <version> -dir <download folder> -ignore-missing
```

When FreeLoop updates itself, it checks the same signature.

</details>

### Build from source

On a Mac you need Go, Node.js, the Xcode command line tools and cmake.

```sh
make tools     # once
make install   # builds the app and puts it in Applications
```

`make install` moves any other copy of FreeLoop it finds to the Trash. For Windows and Linux, see [docs/DEVELOPING.md](docs/DEVELOPING.md#build-and-test).

## First steps

1. **Try the demo.** It needs no key and no network, and shows what FreeLoop allows, asks about and refuses.
2. **Pick an agent** you already use, or add a provider for FreeLoop's own.
3. **Choose a project and describe a task.**

Coming from Claude Code? FreeLoop can copy over your MCP servers, rules, skills and sessions. It changes nothing in Claude Code's files.

## What the rules cannot do

Rules decide what an agent asks to do, and some things are never asked:

- Codex runs what its own rules allow without asking anyone.
- Claude Code doesn't ask in its auto mode. Your deny rules still hold there.
- A command you allow runs with your access to the computer, unless the session runs in the sandbox or in Docker.

To confine an agent, choose the environment **Sandbox** for its session. The built-in agent's commands then run in your system's own sandbox, and any other agent, such as Claude Code, runs whole in a Docker container that FreeLoop makes for the session. [The environments page](frontend/src/help/environments.md#sandbox) says what it holds back and what it doesn't.

## Privacy

No telemetry and no account. Your sessions and settings are readable files in one folder on your computer, and API keys are in the system's keychain. [The privacy page](frontend/src/help/privacy.md) lists every connection FreeLoop can make, and when.

## Develop

```sh
make dev       # run with live reload and a scripted demo provider
make test      # Go tests with the race detector, then frontend tests
make lint      # formatting, vet, architecture boundaries, TypeScript
```

[docs/DEVELOPING.md](docs/DEVELOPING.md) explains how the code fits together, and [docs/ARCHITECTURE.md](docs/ARCHITECTURE.md) why. Sign off each commit (`git commit -s`); CI checks it on a pull request.

[Apache-2.0](LICENSE). Other companies' and projects' names: [TRADEMARKS.md](TRADEMARKS.md).
