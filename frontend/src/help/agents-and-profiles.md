# Agents and profiles

Choose which agent a session runs, sign in to it and save the setup as a profile.

## Built-in and external agents

| Agent | What it is |
| --- | --- |
| Built-in | Freeloop's own. It runs on a provider you add and uses Freeloop's tools: reading and editing files, running commands and searching. |
| External | A separate program Freeloop starts, such as Claude Code, Codex CLI, Copilot CLI, Gemini CLI, OpenCode, goose or Cortex Code. It brings its own model access, so it doesn't use your providers. |

Freeloop never passes an external agent your providers' keys or a vendor login. If an agent can't start, the new-session form says why.

> With the built-in agent, your policy decides every file change and command. An external agent runs its own tools in its own process, and only what it asks about reaches Freeloop, so your deny rules don't apply to the rest. For an agent you don't trust, use a Docker environment.

## Sign in to an external agent

A subscription agent such as Claude Code signs in through its own program, in a terminal. Freeloop starts the unmodified program and never reads, stores or forwards that login.

Most of these agents run on Node.js. When your login PATH has none, or one too old for an agent, its card offers **Install Node.js**: Freeloop downloads the official build from nodejs.org, keeps it only if it is the build Freeloop knows, and runs those agents on it. Nothing else on your computer uses it, and Settings → Providers removes it. When an agent says it isn't signed in, the session shows **Sign in**, which runs the agent's own sign-in in a terminal tab. In a Docker environment the agent signs in inside the session's container, once for each session.

**Settings → Providers** and the new-session form show what each agent needs:

| Agent | What it needs |
| --- | --- |
| Claude Code | Click **Sign in** once, in the session's **Terminal** tab or in the session when it asks. In a project you haven't trusted, it goes by your own settings in `~/.claude` and leaves the project's alone: its `CLAUDE.md`, `.mcp.json`, hooks and skills. |
| Codex CLI | Click **Sign in** once, in the session's **Terminal** tab or in the session when it asks, or add `CODEX_API_KEY` or `OPENAI_API_KEY` as a secret of the session's environment. In a project you haven't trusted, it doesn't start while the project has settings for it (`config.toml`, `rules` or `agents` in `.codex`), since it would act on them without asking. |
| Copilot CLI | A Copilot plan, your own or one an organization gives you. Click **Sign in** once, in the session's **Terminal** tab or in the session when it asks. Each message uses the plan's premium requests, and the organization's Copilot policy must allow Copilot CLI. In a project you haven't trusted, it doesn't start while the project, or the Git repository around it, has hooks for it (`.github/hooks`, or hooks in `.github/copilot/settings.json` or `.claude/settings.json`), since it would run them without asking. |
| OpenCode | Click **Sign in** in the session's **Terminal** tab to add a provider, or add its API key as a secret of the environment. Without either it uses OpenCode's hosted free models, so your prompts and code go there. It starts no subagents here, since what one asks would reach nobody. In a project you haven't trusted, it doesn't start while the project, or the Git repository around it, has settings for it (`opencode.json`, or plugins, tools, agents, modes or commands in `.opencode`), since it would act on them without asking. |
| goose | Install it, then run `goose configure`. It doesn't start with `gemini-cli`, `cursor-agent`, `pi-acp` or `codex` as its provider, since goose runs those agents without anyone being asked. In a project you haven't trusted, it doesn't start while the project has plugins for it (in `.agents/plugins`), since it would run their hooks and programs without asking. |
| Gemini CLI | Add an API key as `GEMINI_API_KEY` in the environment's secrets. Don't use a Google login with it. |
| Cortex Code | Snowflake's agent. Install it with Snowflake's installer, then run `cortex` once to choose a Snowflake connection, signed in through your browser or with a programmatic access token. It bills AI credits to that Snowflake account and runs SQL there with the connection's role. In a project you haven't trusted, it doesn't start while the project has hooks for it (in `.cortex/` or `.claude/` settings), since it would run them without asking. |

Then pick the agent with **Use** and its name in the first-run guide, which also makes it the default for new sessions. Or choose its profile when you start a session.

## Create a profile

A profile is a saved choice of how a session runs, kept as a YAML file in the `profiles/` folder of the app's data folder. The built-in Default profile is the built-in agent with every tool.

![The Profiles page](profiles)

Open **Settings → Profiles** and choose **New profile**, or **Edit** on an existing one. You can set:

- Harness: the built-in agent or an external one.
- Provider, Model and a fallback, for the built-in agent.
- Permission mode, Effort, Token optimizer and Max model calls per message.
- System prompt, added to the built-in agent's own.
- Tools, Skills and MCP servers to offer.
- Whether to read the project's `AGENTS.md` or `CLAUDE.md`.
- Slash commands: a name and a prepared prompt. They work with every agent, beside the agent's own; with the same name as one of the agent's, the profile's is used.

Rules and hooks live in the YAML. Choose **YAML** to edit it.

> A hook can stop a tool call. It can't approve one.

## Choose and switch profiles

- New sessions use the default profile unless you choose another in the new-session form.
- Change the default in **Settings → Sessions**, under Profile.
- To replace the built-in default, choose Edit on Default and save. **Reset** brings the built-in one back.

A session keeps its agent. To carry on with another, open **More actions** and choose a profile under **Continue with**. Freeloop starts a new session on it and tells it what happened in the old one, which stays as it was.

When a session reaches its account or turn limit, or keeps failing, a banner offers to continue on another profile.

## Helpers

A session's agent can start helpers: other sessions that work for it in the background, in its folder, while it goes on. It can send them more, wait for their answers and stop them. A helper may run on another profile, so one agent can hand a search to a cheaper model or a review to another agent. Helpers are listed under their session in the sidebar and in the panel's **Helpers** tab, and the session's cost includes theirs.

- **Starting one asks.** The card says which profile, model and mode the helper would get, and what it is told. **Allow always** allows helpers on that profile for the session; a rule for `helper:<profile>` does it everywhere, and a deny rule for `helper:*` refuses every helper, in bypass too.
- **A helper is never looser than its session.** It runs in the session's mode or a tighter one, with the session's own rules, and what it does asks like any session.
- **At most 4 work at once** for a session, unless changed in **Settings → Network**. A start over that, or on a profile a reached budget holds, is refused, and the agent is told why.
- **Answers come back.** A helper's answer reaches the agent when it waits for it, or, when the agent is idle, in a message of its own, marked as sent by Freeloop.
- The built-in agent has the helper tools itself. Claude Code, Codex and other external agents get them from an MCP server Freeloop gives each of their sessions; Gemini CLI, OpenCode and Copilot may ask about the tool once more before the card.

> A helper has no helpers of its own, and a session in a Docker environment gets no helper tools. A profile turns helpers off with `helpers: false`.

## Subagents an agent starts by itself

Claude Code and Codex CLI can start subagents without Freeloop: when their model sees fit, or when you ask for one, in whatever words. Each gets a session of its own here, with what it was told, what it does and what it answers.

- **Where they are.** A subagent is listed under its session in the sidebar while it works or waits for you. After that it is in the panel's **Helpers** tab, and its card in the conversation leads to it too.
- **You answer what it asks.** The card names the subagent. The rules and the mode are those of the session it works for.
- **Its session is at work until it is done.** **Stop** ends the turn and every subagent in it. To stop only one, open it and choose **Stop this subagent**.
- **Only its agent steers it.** It takes no message, mode or model from you. For one that does, have the agent start a helper.
- **What it costs.** Claude Code counts its subagents with the session. Codex CLI doesn't say what its subagents use, so the session's cost names them as turns not reported.

> Copilot CLI, Gemini CLI and goose don't tell Freeloop about the subagents they start, so those aren't listed. OpenCode starts none here.

## Project profiles

A trusted project can add profiles in its `.freeloop/profiles/` folder. They appear in the new-session form in their own group.

> A project can only tighten what you allow. Its profiles use the built-in agent, start in Ask or Plan, add only deny rules, and can't add MCP servers, a token optimizer or a fallback model.

For a trusted project, the built-in agent reads `AGENTS.md` first, and `CLAUDE.md` if there's no `AGENTS.md`. Freeloop never writes to them, and a profile can turn this off.

## Agents from the ACP registry

Agents that others publish in the ACP registry can be added without writing a preset.

1. In **Settings → Profiles**, under **Agents from the ACP registry**, click **Browse the agent registry**. The first time, choose **Use the official ACP registry**: nothing connects to the registry until an address is set, and the address is kept as `agents.registryURL` in `config.yaml`.
2. Each agent shows how it would run here: an npm package with `npx`, a Python package with `uvx`, or a program downloaded from its publisher. One that cannot run here says why, for example when its download has no SHA-256 to check it with. One that comes with Freeloop says so.
3. **Add** shows exactly what will run, then saves a preset in `presets/harnesses/` with the agent's version pinned. A program is kept only when it matches the SHA-256 the registry lists. The agent comes with a profile of the same name.

When the registry lists a newer version, **Update to …** replaces it; **Remove** deletes the preset and the downloaded program.

> These agents were not tried with Freeloop, and each is marked **Not tried with Freeloop**. An external agent runs its own tools in its own process, so what it does without asking never reaches the permission check. Read what an agent is before adding it.

## Your own agent

To build an agent of your own rather than run an existing one, start from a template that already speaks the Agent Client Protocol, the protocol Freeloop uses with every external agent.

1. In **Settings → Profiles**, under **Your own agent**, click **New harness…**.
2. Enter a **Name** and pick a **Template**: **Python (standard library only)** or **Go (github.com/coder/acp-go-sdk)**.
3. Click **Choose a folder…** to say where it goes, then **Create and open**. Freeloop writes the agent into a new folder there, named after it, and opens `agent.py` or `main.go` in your editor. It also saves a preset, the file that says how to start the agent, in the `presets/harnesses/` folder of the app's data folder.
4. Start a session and choose the agent under **Profile** in the new-session form; it comes with a profile of the same name. As written it answers "You said: …", and `read <path>` shows a tool call that asks Freeloop for a file.

To build it out, replace `respond` in `agent.py` or `main.go` with your own agent: it can call a model, ask Freeloop to read and write files, run commands or ask for permission, and stream its answer. The folder's `README.md` lists those calls, and its test runs the agent the way Freeloop does: `python3 test_agent.py` or `go test ./...`. **Edit** beside the agent under **Your own agent** opens the file again. The protocol itself is described at [agentclientprotocol.com](https://agentclientprotocol.com).

When a file in the agent's folder changes, each session on it stops the agent once its turn is over, and your next message starts it again with your new code.

Like any external agent, it brings its own model access, and your providers' keys don't reach it. For a key it needs, add a secret to an environment in Settings → Environments and choose that environment for the session: the agent gets the secret as a variable. Don't write a key into the preset's `env`, which is plain text and isn't removed from transcripts.

> What it reads, writes and runs through Freeloop, and each permission it asks for, goes through the permission check like any agent's; what its own code does by itself doesn't. **New harness…** approves the preset it makes. A preset written or changed by hand waits under **Waiting for your approval** in Settings → Permissions before the agent runs.

To remove an agent, delete its preset. Its folder stays.
