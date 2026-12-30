# Privacy

What FreeLoop keeps on your computer, what it sends to model providers, and what else it can connect to.

## What stays on your computer

FreeLoop keeps its data in one folder, {{`~/Library/Application Support/freeloop/`|`%AppData%\freeloop\`|`~/.config/freeloop/` (or under `$XDG_CONFIG_HOME`)}}, which only your user account can open. All of it is readable and stays on this computer. There is no telemetry, analytics or crash reporting.

- `sessions/<id>/events.jsonl`: each session's transcript
- `config.yaml`, `providers.yaml`, `rules.yaml`, `mcp.yaml` and the `profiles`, `environments`, `presets`, `optimizers` and `skills` folders: your settings and skills
- `freeloop.db`: the index of sessions and projects
- `logs/freeloop.log`: the app's log

API keys, MCP sign-in tokens and environment secrets are in {{the macOS Keychain|Windows Credential Manager|the system keyring}}. Files such as `providers.yaml` hold only references to them, and provider keys are never placed in the environment of a command.

The prompts you send from the message box are kept for completing and recalling them (Keyboard and the command palette), in the app window's own storage rather than in this folder: up to 500, with secrets FreeLoop knows replaced first. A prompt goes when its session is deleted. The list starts empty with the version that added it, and in server mode each browser keeps its own.

> Transcripts are plain text, protected only by file permissions. FreeLoop replaces secrets it knows about before it saves a transcript. It cannot catch a password you type into a message, a key a command prints from somewhere else, or a secret shorter than eight characters.

## What goes to a provider

When the built-in agent calls a model, the provider you chose receives the conversation, the system prompt, the tool definitions and the skill index. That includes file contents the agent read, command output and files you attach with `@`.

A provider's own terms govern what it does with the data. A model served on your own computer, such as one in Ollama or LM Studio, keeps it there. To see what goes out, open a session's **Info** tab and look under **What the model sees**.

> An external agent builds its own requests. FreeLoop sees only the messages and tool calls, so What the model sees stays empty for those sessions. The agent talks to its vendor under its own sign-in, and FreeLoop never reads or stores that sign-in.

## Other connections

Besides what you configure or ask for, such as providers, MCP servers, agents, SSH machines, a skill's git address or a page the agent fetches with your approval, FreeLoop connects to ten things, and only when you use them:

- The update check is off until you turn on **Check for a newer version once a day** in Settings → Network. It asks GitHub for the latest release and sends nothing about your copy of the app. **Check now** runs it once. A newer version is downloaded only when you click **Download and install** there, from GitHub, and kept only if the FreeLoop project signed it.
- A token optimizer's download happens only when you click its **Install** button, such as **Install RTK**, in Settings → Token optimizers. It comes from GitHub, at a pinned version, and is checked against a known checksum.
- Voice input's speech model is downloaded only when you click **Download** for it, in the message box or in Settings → Voice input. It comes from Hugging Face, and on Windows and Linux whisper.cpp from GitHub, each pinned and checked against a known checksum. What you say is turned into text on this computer and is never sent anywhere.
- Node.js for the agents that need it is downloaded only when you click **Install Node.js** on an agent's card. It comes from nodejs.org, at a pinned version, and is checked against a known checksum. Only those agents run on it.
- Git for Windows is downloaded only on a Windows computer that has none, and only when you click **Install Git for Windows** in the first-run guide or the new-session form. It comes from GitHub, at a pinned version, and is checked against a known checksum. Local-only mode refuses it.
- The public price list is fetched only when you click **Update prices** in Settings → Costs. It is a file the LiteLLM project keeps on GitHub, and the request says nothing about you or your usage. Local-only mode refuses it.
- The npm registry is contacted when a session starts with an agent that is started through `npx`: Claude Code, Gemini CLI, Codex CLI, OpenCode and Copilot CLI. `npx` fetches the agent's package at the version FreeLoop pins and keeps it, so a later start may not need to. It is `npx` that connects, not FreeLoop itself, so local-only mode doesn't stop it.
- The MCP registry is contacted only when you search it from **Browse a registry…** on the MCP servers page. It sends your search words to the registry address you chose.
- The sandbox's container, and the one that guards a Docker environment's files, are made of images that Docker downloads when a session first needs one: from Docker Hub, and for a .NET project from Microsoft. Debian's or Ubuntu's servers and the npm registry have the rest. Local-only mode refuses it.
- The ACP agent registry is read only when you open **Browse the agent registry** in Settings → Profiles, from the address you chose. Adding an agent from it that is a program downloads that program from its publisher, at the version listed, and keeps it only when it matches the registry's SHA-256. Local-only mode refuses both.
- A phone's notification goes to that phone's push service (Apple's, Google's or Mozilla's, whichever its browser uses), and only for a phone where you turned on **Notify me**. The message is encrypted so that only that phone can read it and holds only what happened and a session's ID, never its content. The push service sees that a message was sent and when. Local-only mode sends none.

If you set a search address for the built-in agent's web search in Settings → Network, queries go there. Each search asks you first, unless an allow rule or bypass mode lets it through.

With **Answer my phone** on in Settings → Phone, paired phones read your sessions over your own Tailscale network. FreeLoop itself answers only on this computer; the only connection it makes for the phone is the notification above. Local-only mode turns it off.

## Local-only mode

In Settings → Network, **Local only: the app connects to nothing but this computer** limits the app's own connections to this computer.

![Local only and the other network settings](network)

- Providers and MCP servers elsewhere become unreachable. Ollama, LM Studio and servers on localhost keep working.
- Each blocked attempt is listed on the same page.
- Docker containers created while it is on have no network.

> It doesn't cover programs the app starts, such as commands, external agents and stdio MCP servers. They run as you. Use the sandbox for those.

## Backups, exports and reports

- **Back up configuration…** in Settings → Data writes your settings, providers, profiles, environments, rules, MCP servers, token optimizers and agent presets to one file. Secrets, transcripts and skills aren't in it.
- **Restore from a backup…** shows what it would do first. Anything that could run commands or loosen your policy waits for your approval.
- **Export as Markdown…** and **Export as JSON…** in a session's menu write the conversation to a file you choose, only when you ask.
- **Copy a report**, under **Report a problem** in Settings → Data, copies a short diagnostic to your clipboard, with known secrets and your home folder's path taken out. Nothing is sent anywhere.

> A backup holds any values you typed into config files as plain text, so check it before you share it. An export can hold anything the agent read, so read it before you send it on. The Troubleshooting page says what a report holds.
