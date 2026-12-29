# Environments

Choose where a session's commands run and what each choice holds back.

An environment is what a session's commands run with: variables, secrets, the tools the agent may use and the mode new sessions start in. Manage them in Settings → Environments with **Add environment**, **Edit** and **Delete** (**Reset** for a built-in one). Local and Local, sandboxed are built in.

## Choose an environment

- For one session, use the **Environment** menu in the new-session form. It notes whether commands on this computer ask or run in a sandbox, and when the sandbox does not cover the agent.
- As a default, the form starts on the project's default environment, or on the one chosen in Settings → Sessions for projects without their own.
- **New sessions start in** sets the starting mode. A profile that sets its own mode wins.

A trusted project can suggest one of your environments in `.freeloop/settings.yaml`, with a line such as `environment: sandboxed`. The form then starts on it, marked as the project's suggestion, unless you chose a default environment yourself. It only suggests: a session started any other way, such as from the queue, a schedule or an AFK run, keeps your defaults. An environment you don't have, one waiting for your approval or one that can't run here shows among the project's problems instead.

A session shows what confines it, beside its title and in the sidebar: **Sandbox**, **Docker** or **SSH**. Click it for what the session can reach. **Agent not sandboxed** means that the environment has a sandbox, but the agent runs its own commands outside it. A session with no mark runs on this computer with your full access.

![The Environments page](environments)

If you want the strongest hold on a repository you don't trust, use Docker. For a quick, quieter session on your own code, use Local, sandboxed.

## Local

Commands run on this computer, in the project folder, with your full access.

> Nothing confines them. The permission check still asks before a command runs, but an approved command can read and change anything you can. Local is not a sandbox.

By default, a local environment's commands, agents and terminals can use your SSH agent, so `git push` and `git pull` over SSH work. That also means an approved command can use your SSH keys for anything else, such as logging in to a server.

To prevent it, clear **Commands and agents can use my SSH agent** in the environment. Git over SSH then needs another way in, such as HTTPS.

## Local, sandboxed

Commands run under {{the macOS sandbox|a sandbox, which Windows doesn't have yet: on Windows this environment says so and runs nothing, so use a Docker environment for confined commands|bubblewrap (see Troubleshooting if it won't start)}}. They can only write in the project and read little outside it, so the built-in agent's commands run without asking, and deny rules still win. Leaving the sandbox asks every time. If the sandbox can't be applied, the command doesn't run.

Inside it, commands:

- write only in the project, its caches and temporary files
- can't read your home folder (except common toolchains), shell startup files or git's own config
- can't write `.git/config`, git hooks, nested `.git` or `.freeloop` folders, or other files that tools act on later
- reach only this computer's own network by default

Set **Network** to **This computer only**, **This computer and the hosts listed here** or **None**. With a host list, a tool must use the proxy the sandbox sets up. You can also add more folders it can read or write.

> The sandbox doesn't cover an external agent's own tools, MCP servers, or what you type in a session's terminal. Inside it, reads outside your home folder are open, `/tmp` is shared, and This computer only still reaches anything else listening on this computer. A command can still write a file you later run yourself, such as a `Makefile`.

## Docker

Each session gets its own container, with the project folder shared at the same path. Commands and external agents run inside it, so they see the project and the image, not the rest of your files. A folder that holds something Freeloop never reads, such as your home folder with its SSH keys, can't be used in Docker.

- Give an image, or use the project's `.devcontainer/devcontainer.json`, which needs the project to be trusted.
- A **Setup command** runs once after the container is created, and a **Health check** runs before every session start.
- It needs Docker Desktop, or Colima and the docker CLI.

Most external agents need Node.js in the image, which `node:22-bookworm` has. An agent starts out new in each session's container:

- It is downloaded there once, which can take a few minutes.
- It isn't signed in. Click **Sign in** in the session's **Terminal** tab, once for each session. The login stays in the container and is deleted with it. For an agent that takes an API key, one among the environment's secrets saves you this.
- Codex CLI signs in with a code. Turn on device code login in ChatGPT's security settings first, or have your workspace's admin do it.

> A container is not a vault. It has network access, runs as the image's user (often root), and can change anything in the shared project folder. The exceptions are mounted read-only: the project's `.freeloop` folder, the devcontainer files, and the repository's `.git/config` and git hooks. The rest of `.git` stays writable, so treat such a checkout with care in your own terminal.

## SSH

Commands run on another machine, in a working copy kept in sync with the project on your computer. Enter a **Host**, either a name from `~/.ssh/config` or `user@host`.

Run `ssh` to it once in a terminal and check its fingerprint, because Freeloop doesn't accept a host key by itself. It signs in with your keys and ssh agent, and never reads them.

The other machine is not trusted:

- Secrets, files a deny rule covers and what the project ignores are not copied there.
- Only regular files come back. Settings your computer or an agent would act on, such as `.git`, `.claude` and `AGENTS.md`, do not.
- Other changes do come back, so read the diff before you run anything.
- Your code, and this environment's variables and secrets, go to that machine.

Use a machine you can afford to lose. So far an SSH environment works with the built-in agent only.

## Variables and secrets

- **Variables** are one `KEY=value` per line, added to every command's environment.
- **Secrets** are added with **Add secret**. They're stored in {{the macOS Keychain|Windows Credential Manager|the system keyring}}, handed to commands as variables when a command starts, and removed from transcripts.

Removal covers values Freeloop knows. The text a model already received is not changed, so a secret a command prints can reach the model.

An environment edited by hand in its YAML file waits for your approval in Settings → Permissions before a session can use it.
