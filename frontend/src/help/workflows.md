# Workflows

Work in stages: settle the design, write it down, slice it, and let agents do the unattended parts.

## What a workflow is

A workflow gives a session slash commands, one per stage. The built-in one, **Plan, slice, run AFK**, follows Matt Pocock's way of working with agents:

| Command | What happens |
| --- | --- |
| `/grill <brief>` | The agent interviews you about the brief, one question at a time, each with the answer it suggests. In plan mode, so nothing is written. |
| `/prd` | It writes the design you settled as a PRD in `backlog/prds/`. |
| `/slice` | It splits the PRD into issues in `backlog/issues/`: thin slices through every layer, each marked AFK or human, with what blocks it. Then it commits them. |
| `/afk` | Opens the AFK run's dialog. |
| `/review` | A second agent reviews this session's changes, read-only. |
| `/cleanup` | Moves finished issues and PRDs out of the project. |

Every tool call still goes through your policy, in every stage.

## Start one

1. Open **Settings → Workflows** and click **Install skills**. The stages' skills go into Freeloop's own skill store, with their source recorded. Nothing is written to `~/.claude` or the project.
2. In a session, choose the workflow in the list beside the optimizer, or pick **Start a workflow…** in the palette (⌘K) for a new session.
3. Type `/` to see the stages.

![The Workflows page](workflows)

**For new sessions** on the Workflows page sets a default, and a profile can choose its own. **Off** on either wins.

## The backlog

Issues are Markdown files the agents write and the app reads, in a trusted project only:

![The Board with a project's backlog](board)

```
---
title: Search drafts
status: open        # open or done
type: afk           # afk: an agent may do it alone; human: it needs you
blockedBy: [001-store-a-draft]
---
```

The **Board** shows a row for each trusted project that has a backlog, with a card for each issue in four columns: **Backlog**, **Working**, **In review** and **Done**. A card shows its title, its number, whether an agent (AFK) or a person does it, and what it waits on. **Backlog** says first what is **Ready for an agent**, then what is **For you**, then what is **Blocked**. An issue the app can't read counts as one for a person. A project that has a backlog folder but that you have not trusted shows a row with a **Trust project** button; nothing in its folder is read until you trust it. With no backlog anywhere, the Board says so and offers **Start a workflow…**. Where each issue stands comes from its file and the run, so you don't move cards. Ordinary sessions are not on it: they are in the sidebar.

**Add issue** at the top of a row's Backlog writes a new issue as the backlog's next file. Click a card for its panel: the issue's text, its file, what it waits on and holds up, and the sessions that worked on it, each of which opens. From there you can:

- **Work on this…** open a session of your own on the issue, which is how an issue for you gets done. Its first message is in the box, for you to look over.
- **Mark done**, or **Open it again**.
- **Edit** its title, who does it, what it waits on and its text.
- **Delete** it, unless another open issue waits on it.

Each change is a commit of its own, which git history keeps. While a run has the issue, or did it on a branch you have not merged yet, the buttons are off and the panel says why.

When an agent working on an issue needs you, its card stays in **Working** with a strong **Waiting for you** mark, and the request, an approval or a question, is on the card: answer it there, or choose **Open its session**. The Board's header counts such issues, and clicking it takes you to the first.

In **In review**, an issue is **Agent reviewing** while the second agent reads it, and **Ready for your QA** when it is your turn: the card shows the start of the review's answer. **QA done** moves it to **Done**; **Send back…** has it done again, see below. If a run stops at an issue, it goes back to **Backlog** with a red note saying why, until the next run starts.

**Done** shows the last five issues of a project, the newest first; **Show all** shows the rest. The arrow beside a project's name folds its row away, and it stays folded, except that a row with an issue waiting for you opens by itself. With several projects, the list in the header shows one of them or all.

**Archive finished** removes done issues, and PRDs whose issues are all done, in a commit of their own, so later agents aren't misled by stale docs. Git history keeps them: `git log -- backlog/` lists them and `git show` brings one back.

## Run the AFK issues

**Run AFK issues…** on the Board, `/afk`, or **Run AFK issues: <project>** in the palette opens the run's dialog. It shows the issues to do, the profiles for them and their reviews, and the commands the run will want: its own git commands and your project's tests and checks.

- Untick the issues this run should leave. The dialog says when one you ticked waits on one you did not.
- **Allow for this run's sessions** lets those commands run without asking, for the run's sessions only. Anything else still asks, and waits in **Needs attention** until you answer.
- The run does one issue at a time, each in a fresh session, in a git worktree and branch of its own. Your checkout stays as it is. It can also do several at once; see below.
- An issue is done when its file says `status: done`. Then the run commits what's left and a second agent reviews it, before the next issue starts.
- In a project with a **check** (see **Sessions and panes**), the issue is done only once the check passes too. The dialog names the project's check, or offers the project's own commands, such as `make test`, to choose one from. A failure goes back to the issue's session first; if the check still fails after the last round, the issue is open again.
- When Claude Code reaches a limit of your account half way through an issue, a review or a merge, the run waits for the reset, a weekly limit's too, and then goes on in the same session. The Board says which limit it is and when it resets. Freeloop has to be open and the computer awake for the run to go on. Other agents don't say when they reach a limit, so there the run stops.
- The computer doesn't go to sleep by itself while a run works, nor while the run waits for a limit that resets within six hours. Closing the lid can still put it to sleep; the run then goes on once it wakes. **Keep this computer awake while a run works** in Settings → Workflows turns this off.
- It stops when no AFK issue is ready, at its cap, when a budget is reached, when a session ends without marking its issue done, or when an issue's check still fails. **Pause** and **Stop** are on the Board.

> The backlog must be committed first: the run starts from the last commit.

A schedule can start a run overnight: in **Settings → Schedules**, choose **An AFK run of the backlog** under **It starts**.

### Several issues at once

Set **Issues at once** in the run's dialog above 1, up to **Sessions at once** in Settings → Workflows, and the run works on that many unblocked issues side by side.

- Each issue gets a fresh worktree and branch of its own, started from the run's branch. The run's branch belongs to a session named **AFK run: <project>**, which does no work itself.
- When an issue is done and reviewed, it joins the run's branch. If nothing else came in between, the app moves the branch forward. Otherwise a merge session merges it, resolves conflicts and runs the tests, and the project's check has to pass; the card says **Waiting to merge**, then **Merging into the run**.
- Only then is the issue **Ready for your QA**, and only then do the issues it blocked start. Its session is archived, which removes its worktree and keeps its branch.
- The dialog offers `git merge *` to allow with the other commands. Without it, the merge session asks and waits on the issue's card.
- After a failure the run winds down: it starts nothing new, lets the issues under way finish and merge, then stops and says why. **Stop** ends it at once, and its sessions with it.

> Several at once costs more than one at a time: each worktree runs your project's setup, and each merge is a session. The run's cost says how much of it was merging.

## QA what it did

Each finished issue waits in **Needs attention** as **Ready for QA**, with the review's answer. Try the change, then answer on its card, in **Needs attention** or in **Show the run**:

- **QA done** when it is right.
- **Send back…** when it is not, with what is still wrong. Your note goes to the end of the issue's file, and an agent does the issue again on the run's branch, with a review of its own. A run that had ended goes on for it. Once the run's worktree is gone and its branch merged, the issue is open in the backlog again instead, for the next run.

When every issue of an ended run is checked, its row on the Board offers **Merge the run's branch**, which merges it into the branch your checkout is on. A merge that conflicts is undone. Until then no other run starts in the project: it would start from your checkout, without that work. **Open the run's session** beside it has the changes in its Diff tab, and the pull request if you'd rather open one.

## Add your own

Put a file in the `workflows` folder of the data folder. It runs only after you click **Approve** on the Workflows page, and any change to the file needs approving again. A workflow can never turn asking off. `atOnce` under `afk` sets how many issues its run works on at once.
