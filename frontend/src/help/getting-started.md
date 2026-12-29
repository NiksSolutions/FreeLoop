# Getting started

Go from a fresh install to your first session.

## Try the demo

Choose **Try it with a demo** on the first screen, or press ⌘K and pick **Try the demo**. It needs no key and no network.

![The demo session, waiting for an approval](demo)

- It creates a scratch project and starts a session on a scripted agent.
- The agent tries things your policy allows, asks about and refuses, and you answer the approvals as in a real session.
- **Remove demo** in the session's banner deletes the demo session, its scratch folder and its project entry, and nothing else.

## Follow the first-run guide

**Welcome to FreeLoop** walks you through four steps the first time you open the app.

- Choose how agents run: pick an agent you're signed in to with **Use** and its name, or open **Use an API key or a local model** and add a provider.
- Import from Claude Code (optional): brings its MCP servers, permission rules and skills.
- Choose a project with **Choose…**. The **Trust this project** box is off by default.
- Start a session: the form opens with your folder filled in.

**Skip the guide** ends it. To see it again, press ⌘K and choose **Setup guide**.

## Add a provider

A provider is a model service the built-in agent talks to. You don't need one for an agent you're signed in to.

![The form for adding a provider](add-provider)

- Open **Settings → Providers** and choose **Add provider**.
- Pick the Kind, check the Name and Base URL, and paste the API key. Local servers don't need one.
- Optionally set a Default model, then choose **Save**.

Saving tests the connection and lists the models. Keys go to {{the macOS Keychain|Windows Credential Manager|the system keyring}}, not to a file. See Providers for more.

## Start your first session

Choose **New session** in the sidebar, or press ⌘K and pick it.

![The new-session form](new-session)

- Pick the Project, or choose a folder with Choose….
- Leave Profile on its default. For the built-in agent, pick a Provider and a Model.
- Leave Permission mode on its default. Unless your profile or environment says otherwise, that's Ask, so the agent asks before it changes files or runs commands.
- Choose **Start session**, then describe a task in the message box.

## Trust a project

A project folder is untrusted until you say otherwise, because a repository can hold files that steer an agent. Until then, sessions in it use your global settings only. FreeLoop doesn't read its `AGENTS.md` or `CLAUDE.md` or its `.freeloop/` settings, run its hooks, or run `git status` in it.

A repository can also hold settings for the agents themselves, such as `.mcp.json` or `.claude/settings.json`, and those can start programs without asking. In a project you haven't trusted, Claude Code leaves all of them alone, and Codex CLI, Copilot CLI, Cortex Code, goose and OpenCode don't start while it has any for them. Gemini CLI takes a project's settings only in a folder you trusted in Gemini CLI itself.

- In the new-session form, **Do you trust this folder?** lists what trusting would allow: the project's hooks, its check, and the files an agent acts on by itself. Choose **Trust this project**, or start without it.
- In a running session, choose **Trust project** in the banner.
- To take trust back, choose **Stop trusting this project…** in **More actions** (**⋯** in the header) or the command palette.

An agent that is running takes up your answer by starting again, as soon as it is idle.

Codex CLI, Copilot CLI, goose and OpenCode read a project's `AGENTS.md` and skills by themselves, also in one you haven't trusted. What those say can steer the agent, but your mode and your rules still decide what it may do when it asks.

Working in its own worktree, Bypass mode, starting from a GitHub issue and comparing profiles need trust.

> Trust doesn't turn off approvals: the agent still asks, and a project's `.freeloop/` files can tighten permissions but never loosen them. Trust does let the project's hooks, its check and what it sets up for an agent run. What its settings for an agent allow, such as the allow rules in `.claude/settings.json`, can then run without asking, past your deny rules too. So trust only folders whose contents you know.

## Where to go next

- Sessions and panes: the message box and several sessions at once.
- Agents and profiles: external agents and profiles.
- Permissions and the policy: how approvals and rules decide.
