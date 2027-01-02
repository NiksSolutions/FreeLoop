# Sessions and panes

Work in a session, keep many in order, and see several side by side.

## Start a session

Choose **New session** in the sidebar or press ⌘K and pick it. In the message box:

![A session, with the sessions on the left and the right panel open](session)

- Enter sends, Shift+Enter adds a line.
- `@` attaches a file from the project.
- `/` lists commands: the modes and what the agent offers.
- Drop files on the session, or use **Attach files**, to attach them: pictures go to the model as pictures, short text goes in the message, and anything larger or not text, up to 500 MB, is copied into the project's `.freeloop-attachments` folder, which git ignores, for the agent to read from there. Pasted files go in the message, so they must be pictures or short text.

While a turn runs, a new message waits in a queue until the turn ends. **Stop** ends the turn. Claude Code may also begin a turn by itself, as when a command it left running is over; the conversation then says that the agent went on by itself.

## Answer approvals

When the agent wants to do something your policy doesn't decide, a card appears with the command or files. Choose **Allow once**, **Allow always** or **Deny**, and add a note for the agent if you like.

![An approval card in the conversation](approval)

> **Allow always** saves a rule. The menu beside it decides whether it holds for this session or everywhere.

## Go back or branch off

Point at one of your messages:

- **Rewind to here** puts the files and the conversation back to before that message, and the message back in the box. It asks first. The files are the whole folder's: while another session working in the same folder is in a turn, the rewind is refused, and a session there that changed files since is told in its conversation.
- **Fork from here** starts a new session with the conversation up to that message.

When the context is 80% full, **Compact context** in the header summarises the conversation so each message sends less.

## Check the work when a turn ends

A project can have a **check**: a command that shows whether the work holds, such as `make test`. When an agent ends a turn in which files changed, FreeLoop runs the check itself, so "done" is more than the agent's word. It is the same for every agent.

Set it in the new-session form of a trusted project, with **Add a check…**:

- **Command** runs where the session's own commands run. Any exit code but 0 is a failure.
- **Rounds** is how often a failure goes back to the agent for each message you send: 3 times, unless you set another number. Each round is a turn of the agent and costs one. 0 only shows the result.
- **Minutes** is how long the command may take: 10, unless you set another number. A check that runs out of time is shown and not sent back.

![A check that failed, went back to the agent and passed](check)

The conversation shows each check, how it ended and the end of what it printed. The session counts as working until the check is over, and **Stop** ends it. A turn that changed no file, failed or was stopped has no check.

To switch it off for one session, open the right panel's **Settings** tab and untick **Run it after each turn that changed files**.

A project can bring its own check in `.freeloop/check.yaml`. What you set in FreeLoop comes first.

> A check knows only what its command tests. It doesn't notice a test the agent weakened to make it pass; a second agent's review reads the changes and may see it. And it runs without asking, with the tests and build files as the agent left them.

## Keep sessions apart with worktrees

**Work in its own git worktree and branch**, in the new-session form, gives the session its own checkout, so sessions in one project don't edit the same files. It needs a trusted project.

To bring the work back, commit it, then choose **Merge…** in the Diff tab. Only committed work is merged.

## Organize

- **Rename, tag, archive, delete:** in the session's ⋯ menu, or right-click it in the sidebar.
- **Find:** the filter button beside **Find a session** groups and filters by status, tag, archived, agent and when a session was last used: today, in the last 7 days or in the last 30 days. **Save filter…** keeps one.

> Deleting removes the transcript from disk. It can't be undone.

## Several at once

| View | What it's for |
| --- | --- |
| Panes | The buttons at the foot of the sidebar show one to four sessions. Three stand as one beside two stacked, or side by side in columns. Drag a session in, or ⌘-click it. |
| Board | One card per issue of a workflow's backlog, a row for each project: Backlog, Working, In review, Done. |
| Needs attention (⌘0) | Everything waiting for you, across projects. J and K move between requests. |

![Needs attention, with a request waiting](attention)

## The right panel

**Panel** in the session header shows it.

| Tab | Shows |
| --- | --- |
| Approvals | What waits for you, what you decided, and the rules by where they come from |
| Diff | Changes since the session started; stage, commit, merge |
| Files | The project, with the agent's changes marked; read files, and edit Markdown |
| Terminal | A shell in the session's environment |
| Preview | Your running app, by port |
| Settings (the gear) | What the session runs on, its permissions, folders and tools, tokens, cost and what the model sees |

Where the tabs' names don't fit beside each other, a tab shows its icon alone, and its tooltip says its name. In a narrow panel, **Files** shows the tree or the file you chose; the arrow before the file's name goes back to the tree.

A Markdown file opens formatted. **Edit** shows its text to change, and **Save** or ⌘S writes it; until then the file stays as it was, and what you typed is kept when you open something else. If the agent changes the file meanwhile, FreeLoop asks which version to keep. Other files open in your editor with **Open in editor**.

> The Terminal runs as you, with no approvals, and the agent doesn't see what you type there.

The Terminal opens without starting the agent. For an agent that signs in with a command of its own, such as Copilot CLI, it has **Sign in to …**, which runs that command in a new shell, on the Node.js the agent runs on; the agent keeps its login, and FreeLoop never sees it.
