# Permissions

How FreeLoop decides what an agent may do, and how you change it.

## How a request is checked

Every file read, edit, command and tool call goes to one permission check, for the built-in agent and external agents alike. It looks at protected paths, deny rules, the mode and allow rules, in that order, and puts to you whatever none of them settles.

Nothing is approved because time ran out. Each decision is recorded in the transcript, with who made it.

> An external agent such as Claude Code runs some tools inside its own process. What it does without asking never reaches FreeLoop.

## Pick a mode

The mode menu beside the message box shows the current mode.

| Mode | What it does |
| --- | --- |
| **Ask** | Reads inside the project go ahead. Edits and commands ask, unless a rule decides. |
| **Accept edits** | Edits inside the project go ahead. Commands still ask, and so do edits to files other programs act on later, such as `AGENTS.md` or `.github`. |
| **Plan** | Only reads. The agent proposes a plan for you to approve; everything else is denied until then. |
| **Auto** | The agent approves for itself. Only some agents offer it, and FreeLoop sees only what they still ask about. |
| **Bypass** | Calls run without asking. Protected paths, deny rules and hooks still hold. |

> New sessions start in Ask, Accept edits or Plan. You choose Auto or Bypass inside a session, and only in a trusted project. Bypass first needs **Allow bypass mode to be chosen for a session** in Settings → Permissions. A command that leaves a sandbox asks every time, even in bypass.

**Subagents.** The built-in agent can hand a task to a subagent. It runs on the session's model and in its mode, or in Ask if the session is in Auto or Bypass. Ask the agent for subagents on another model, or for ones that work without asking, and it shows you a form: you choose the model and the mode its subagents run in from then on, until it asks again or FreeLoop restarts. Bypass is offered only where you could choose it for a session, and while the session plans, its subagents only read.

## Rules

A rule names a tool and, optionally, a command or path, and allows or denies it. Global rules come from Settings → Policy or **Always: everywhere** and live in `rules.yaml`. **Always: this session** saves a rule that ends with the session. Environments, profiles and trusted projects can carry rules too, but a project's rules can only deny.

![The Policy page, with a check and three deny rules](policy)

- A deny rule wins at every scope and in every mode, bypass included.
- An allow rule never lifts plan mode or protected paths.
- A deny rule on a path that names `write_file` or `edit_file` holds for both, and for an external agent's edits, which are judged as `edit_file`. An allow rule covers only the tool it names.
- A shell rule ending in a space and `*`, such as `git push *`, matches a prefix, and only approves a single plain command, never a chain, pipe or redirection. The same goes for `*` alone, which matches any command. Anywhere else the `*` stands only for itself: `git push*` stops no push, and FreeLoop says so beside such a rule.
- A shell deny rule matches the words the shell will run, so `git "push"`, `git p\ush`, `noglob git push`, `eval "git push"` and `sh -c 'git push'` are all `git push`, and flag letters are read as a set: a rule on `rm -rf *` also stops `rm -fr`, `rm -r -f`, `rm -rfv` and `rm --recursive --force`. A rule that ends in `*` finds its flags wherever they stand on the command: `git push --force *` also stops `git push origin main --force` and `git push -f origin`. A long option is a word of its own, so `--force-with-lease` needs its own rule.
- A command that builds its program or its subcommand when it runs, such as `$a push` or `git "$sub"`, cannot be compared with a deny rule. While a shell deny rule could apply to it, no allow rule approves it (it asks) and bypass mode refuses it. It asks in the sandbox too, where other commands run without asking, and so does a command with a variable that could be a word or a flag of the rule, such as `rm -f "$x"` under a rule on `rm -rf *`. Bypass mode runs that one: it doesn't see a word or a flag that comes from a variable.
- A deny rule for an MCP tool, such as `mcp__github__delete_*`, holds for external agents too. `mcp__github__*` closes the whole server, and an external agent isn't given it at all. An allow rule for an MCP tool covers only the built-in agent.
- Gemini CLI and Copilot CLI don't say which MCP tool they ask about. While a deny rule names one, each of their MCP calls asks, and bypass mode refuses it. Codex and Copilot CLI run a tool without asking when its server marks it as read-only; only closing the whole server stops that.
- Gemini CLI doesn't name the command it asks about in a way the rules can read. Each of its commands asks you, whatever your allow rules say, and bypass mode refuses it while a deny rule for commands exists.
- What the settings of Claude Code, Gemini CLI and OpenCode allow, yours or a trusted project's, doesn't count here: you're asked until a rule in FreeLoop allows it. **Import from Claude Code…** in Settings → Data copies the rules you have there. What Claude Code's settings deny still holds. What those of Gemini CLI or OpenCode deny asks you instead, and bypass mode allows it, so add a deny rule in FreeLoop too.
- goose doesn't ask about a tool you set to always allow in goose itself, so no rule holds for that. A script in its Code Mode, and a subagent started from a recipe or with another agent as its provider, can run commands it doesn't ask about: while a deny rule for commands exists, each of them asks, and bypass mode refuses it.
- goose can run another agent as its provider, such as Claude Code or Copilot CLI. It doesn't say what kind of call that agent asks about, so each one asks you, whatever your allow rules say, and bypass mode refuses it. With `gemini-cli`, `cursor-agent`, `pi-acp` or `codex` as the provider nobody would be asked, so goose doesn't start: choose another provider with `goose configure`, or start Gemini CLI or Codex itself in FreeLoop.

On an approval card, **Allow always** saves a rule for exactly that command or path. When one rule can't cover the call, such as a call on several files, it allows the call once and saves nothing. The same goes for **Always: everywhere** on a command that carries what looks like a password or a token, which a rule would keep in `rules.yaml`; the card says so before you choose, and Settings → Policy marks such a rule saved earlier. The other answers are **Allow once** and **Deny**. The shortcuts are ⌘↩, ⌘⇧↩ and ⌘⇧⌫.

> A deny rule can't stop what an external agent does without asking, since that never reaches FreeLoop. That is what Codex's own rules allow (yours in `~/.codex/rules` and a trusted project's), and commands an agent knows to only read, such as `ls`. Settings → Policy lists it for each agent. Claude Code is the exception: it gets your deny rules when it starts, so they hold in its auto mode too.

In a trusted project, a new deny rule for commands holds for Claude Code at once. One for files or MCP tools holds for what it does without asking once it starts again: use **Restart the agent when idle** in the session's **Settings** tab. The same goes for a deny rule you remove. A call Claude Code refuses by itself this way shows as failed in the session.

## Protected paths and secret files

Some places are never read or written, in any mode, whatever a rule says. They include `~/.ssh`, `~/.aws`, your {{keychain files|credential files|keyring files}}, browser data, other tools' sign-in files and FreeLoop's data folder. Settings → Policy lists them under **Protected paths**.

To protect a path of your own for a piece of work, open the session's **Settings** tab in the right panel, the gear, and use **Protect** under Permissions, for that session or for all sessions. It saves a deny rule for every tool on the path and what is under it, which holds in every mode, bypass included, and in the sandbox; **Remove** takes it away. The built-in ones can't be removed.

In a project:

- Agents never write into `.git` or `.freeloop`, or outside the project.
- Reading outside the project asks.
- Reading a file whose name says it holds secrets, such as `.env`, also asks, unless an allow rule covers it or the session is in bypass. A search over a folder leaves such files out and says which, unless you name them in the path or the include, which asks.

> These checks cover the file tools. An approved shell command runs as you, unless the environment is sandboxed.

A session can work in more folders than its own, such as an app and its library. In its **Settings** tab, **Add a folder…** under Folders opens your system's folder picker; the session then reads and writes in that folder as in its project, under the same rules: never into its `.git` or `.freeloop`, and secret files ask. **Remove** takes it away again, and **Remember for this project** gives the project's next sessions the folder too; the list is kept in FreeLoop's data, never in the project. The folder's `AGENTS.md` is read only if it is a trusted project. Git, the Diff tab, checkpoints and `@` mentions stay with the session's own folder. In the sandbox, commands write there too, with the same folders kept closed. An external agent such as Claude Code is told of the folders when it starts, where it can take them, and a change reaches it when it starts again. In Docker the folder is mounted in the session's container, which is made again with it when the session next starts. A session over SSH can't take another folder, and says why.

## Hooks

A hook is a shell command that runs at a point in a session. In Settings → Permissions, under **Hooks**, choose **Add a hook**, pick **Session start**, **Before a tool call**, **Before asking you** or **After a tool call**, and press **Save**. The default timeout is 30 seconds.

![Bypass mode and hooks in Settings → Permissions](permission-settings)

The hook gets the event as JSON on standard input, and its exit code decides:

- 0 goes on.
- 2 blocks, with standard error as the reason. A blocked call is denied and a blocked session start stops the session. After a tool call runs once the call is done, so 2 there only shows its objection.
- Anything else, a timeout or a hook that can't start is a failure. If a guard hook (Before a tool call or Before asking you) fails, the call asks you, even where the mode or an allow rule would have allowed it. Other hooks report the failure and the session goes on.

> A hook can block a call but never approve one. A project's hooks, in `.freeloop/hooks.yaml`, run only once you trust the project, and only as the set you saw then or approved since.

## Check a decision and approve waiting items

In Settings → Policy, **Would this be allowed?** judges a command, edit, read, fetch or MCP tool without running it. Pick where, a mode and an action, enter the command, path, URL or tool, and press **Check** to see the verdict and why.

A hook, allow rule, environment, agent preset, setting, token optimizer choice or MCP server address that arrived outside the app, such as from a restored backup or a hand edit, does nothing until you approve it under **Waiting for your approval** in Settings → Permissions. A trusted project's hooks, worktree scripts (`.freeloop/worktree.yaml`) and check (`.freeloop/check.yaml`) wait again when they change. Approve only what you recognize. Deny rules need no approval and apply at once.
