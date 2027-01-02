# Environments

Choose where a session's commands run and what each choice holds back.

An environment is what a session's commands run with: variables, secrets, the tools the agent may use and the mode new sessions start in. Manage them in Settings → Environments with **Add environment**, **Edit** and **Delete** (**Reset** for a built-in one). Local and Sandbox are built in.

## Choose an environment

- For one session, use the **Environment** menu in the new-session form. It says what holds the agent there, and offers the sandbox where nothing does.
- As a default, the form starts on the project's default environment, or on the one chosen in Settings → Sessions for projects without their own.
- **New sessions start in** sets the starting mode. A profile that sets its own mode wins.

A trusted project can suggest one of your environments in `.freeloop/settings.yaml`, with a line such as `environment: sandboxed`. The form then starts on it, marked as the project's suggestion, unless you chose a default environment yourself. It only suggests: a session started any other way, such as from the queue, a schedule or an AFK run, keeps your defaults. An environment you don't have, one waiting for your approval or one that can't run here shows among the project's problems instead.

A session shows what confines it, beside its title and in the sidebar: **Sandbox**, **Docker** or **SSH**. Click it for what the session can reach. **Agent not sandboxed** means that the environment has a sandbox and this session's agent runs outside it: it began before FreeLoop could sandbox it, or in an AFK run that could not. A session with no mark runs on this computer with your full access.

![The Environments page](environments)

For a repository you don't trust, or an agent that should work without asking for each command, use Sandbox.

## Local

Commands run on this computer, in the project folder, with your full access.

> Nothing confines them. The permission check still asks before a command runs, but an approved command can read and change anything you can. Local is not a sandbox.

By default, a local environment's commands, agents and terminals can use your SSH agent, so `git push` and `git pull` over SSH work. That also means an approved command can use your SSH keys for anything else, such as logging in to a server.

To prevent it, clear **Commands and agents can use my SSH agent** in the environment. Git over SSH then needs another way in, such as HTTPS.

## Sandbox

In the sandbox a command can only write in the project, and read little outside it. So commands run without asking you, and deny rules still win: only a command that may hide from them what it runs asks. If the sandbox can't be applied, nothing runs. What it is made of depends on the agent:

- **The built-in agent** has FreeLoop run its commands. They run under {{the macOS sandbox|a container too, as Windows has no sandbox FreeLoop can use|bubblewrap (see Troubleshooting if it won't start)}}.
- **Every other agent**, such as Claude Code or Codex CLI, runs its commands itself. FreeLoop makes a Docker container for the session and starts the agent in it.

Installed packages that pnpm, Bun or uv linked from a store all your projects share are read-only in the sandbox, as a change to one would reach every project. The conversation says which they are and how to install them as copies.

### Agents in a container

The agent, its commands, its MCP servers and the session's terminal run in the container. It:

- sees the session's folders and nothing else of this computer: not your other files, SSH keys, logins or agent settings
- can't change files there that other tools act on, such as `.git/config`, git hooks, `CLAUDE.md` or `.vscode`. If a program changes one all the same, FreeLoop stops the sandbox and puts it back
- reaches only the hosts the agent needs and those the environment lists. When a program is kept from another, the conversation says so, with **Allow** beside it

**Docker.** Docker Desktop, OrbStack, Colima or another Docker has to be installed; FreeLoop starts it. An agent's first session makes the container's image, which takes a few minutes. After that a session starts in seconds.

**Signing in.** Click **Sign in** in the first session. From then on the agent is signed in for all its sandboxes. The login is kept in a Docker volume that only the agent reads; **Sign out** in Settings → Environments removes it. An API key among the environment's secrets works too, and Gemini CLI needs one.

**Tools.** Every container has git, Node.js and Python. A project in Go, Rust, Java, .NET, Ruby, PHP, Elixir or Swift gets the official image for it. For anything else name an image under **Container image**, built on Debian or Ubuntu. goose and Cortex Code need one that has them installed.

**Packages.** npm, pip and the other registries can't be reached until you allow them, in the conversation or under **Network** in the environment.

Some things work differently in there:

- The container is Linux. Packages installed in it, such as `node_modules`, are for Linux and may not run on this computer. In a worktree of its own a session keeps them apart.
- A server started in it doesn't open in your browser, and `git push` over SSH doesn't work.
- A folder with a Git repository of its own in it, such as a submodule, can't be renamed or deleted there, and neither can one with a file a deny rule covers. Do that yourself.
- An AFK run has an agent in the sandbox once the agent has worked there in the project. The run's dialog says when one stays outside.

### The built-in agent's commands

{{Under the macOS sandbox|In the container|Under bubblewrap}} commands:

- write only in the project, its caches and temporary files
- can't read your home folder (except common toolchains), shell startup files or git's own config
- can't write `.git/config`, git hooks, nested `.git` or `.freeloop` folders, or other files that tools act on later
- can't rename or delete a folder with a Git repository in it
- reach only {{this computer's own network|the hosts the environment lists|this computer's own network}} by default

{{Leaving the sandbox asks every time.|Nothing leaves the container.|Leaving the sandbox asks every time.}} MCP servers run outside it.

FreeLoop looks at what commands left in the project. A new Git repository that would have git run a program is taken out, and the conversation says where it is. It also names other new files that tools act on. Look at them before you open the project elsewhere.

### Network and folders

Set **Network** to **This computer only**, **This computer and the hosts listed here** or **None**. With a host list, a tool must use the proxy the sandbox sets up. A container never reaches this computer, whatever you set. You can also add more folders it can read or write.

> No sandbox is perfect. A command can still write a file you later run yourself, such as a `Makefile`, so read the diff. An agent that is led astray can send what it has read to the hosts it reaches and use its login there, so allow few. Some hosts lead further than FreeLoop can see: the servers of Google, PyPI and crates.io answer for other sites too. {{Outside a container, This computer only still reaches anything else listening on this computer.|A container is a Linux machine that Docker shares among all of yours.|A container shares this computer's kernel, and outside one, This computer only still reaches anything else listening on this computer.}}

## Docker

For a devcontainer or a setup of your own. Each session gets its own container, with the project folder shared at the same path. Unlike Sandbox, it reaches the whole internet, and its commands ask. Commands and external agents run inside it, so they see the project and the image, not the rest of your files. A folder that holds something FreeLoop never reads, such as your home folder with its SSH keys, can't be used in Docker.

- Give an image, or use the project's `.devcontainer/devcontainer.json`, which needs the project to be trusted.
- A **Setup command** runs once after the container is created, and a **Health check** runs before every session start.
- It needs Docker Desktop, or Colima and the docker CLI.
- Git works in it, but an agent can't create new worktrees there. The same goes for Sandbox.
- A small container beside it guards the files that are read-only there. Its image, which Sandbox builds on too, is downloaded once, about 450 MB.

Most external agents need Node.js in the image, which `node:22-bookworm` has. An agent starts out new in each session's container:

- It is downloaded there once, which can take a few minutes.
- It isn't signed in. Click **Sign in** in the session's **Terminal** tab, once for each session. The login stays in the container and is deleted with it. For an agent that takes an API key, one among the environment's secrets saves you this.
- Codex CLI signs in with a code. Turn on device code login in ChatGPT's security settings first, or have your workspace's admin do it.

> A container is not a vault. It has network access, runs as the image's user (often root), and can change anything in the shared project folder. Read-only are the project's `.freeloop` folder, the devcontainer files, and the repository's `.git/config` and git hooks. If a program changes one all the same, FreeLoop stops the container and tells you. It puts the file back, and takes out what was added to a folder. The rest of `.git` stays writable, and so do hooks a project keeps among its files, such as `.husky`, so treat such a checkout with care in your own terminal.

## SSH

Commands run on another machine, in a working copy kept in sync with the project on your computer. Enter a **Host**, either a name from `~/.ssh/config` or `user@host`.

Run `ssh` to it once in a terminal and check its fingerprint, because FreeLoop doesn't accept a host key by itself. It signs in with your keys and ssh agent, and never reads them.

The other machine is not trusted:

- Secrets, files a deny rule covers, what the project ignores and the files of git submodules are not copied there.
- Only regular files come back. Settings your computer or an agent would act on, such as `.git`, `.claude` and `AGENTS.md`, do not.
- Other changes do come back, so read the diff before you run anything.
- Your code, and this environment's variables and secrets, go to that machine.

When the connection drops, or a command changes more than comes back at once, the next command goes on with it. If the session starts again before everything is here, the old working copy stays on that machine, and a message says where.

Use a machine you can afford to lose. So far an SSH environment works with the built-in agent only.

## Variables and secrets

- **Variables** are one `KEY=value` per line, added to every command's environment.
- **Secrets** are added with **Add secret**. They're stored in {{the macOS Keychain|Windows Credential Manager|the system keyring}}, handed to commands as variables when a command starts, and removed from transcripts.

Removal covers values FreeLoop knows. The text a model already received is not changed, so a secret a command prints can reach the model.

An environment edited by hand in its YAML file waits for your approval in Settings → Permissions before a session can use it.
