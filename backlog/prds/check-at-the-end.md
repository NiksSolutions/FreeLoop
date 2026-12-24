---
title: The app runs the project's check when an agent says it is done
status: open
---

## Problem

An agent ends its turn when it thinks it is done, and nothing in Freeloop checks whether that is true. A hook can run at a session's start and around a tool call (EXT-005), but not when a turn ends. The user finds out later that the tests fail, and pays for another turn to say so.

An AFK run rests on the same word. Its sessions are asked to run the project's tests, but the engine counts an issue done from its file's status alone (WFL-005). The review that follows reads the changes and does not run the tests. Issues that build on a broken one start from it.

A rough count over one user's 20 remaining sessions on 2026-12-24: in 22 of 92 turns that edited code with a file tool, no command that could build, test or run code followed the last edit. The transcripts do not record whether a check passed, so how often "done" was wrong cannot be counted today.

## Solution

A project can have a check, such as `make test`. When an agent ends a turn in which files changed, Freeloop runs the check itself.

- It passes: the turn is done, and the conversation says that the check passed.
- It fails: the end of the output goes back to the agent as its next message, marked as coming from the app, and the agent goes on. When it ends again, the check runs again.
- After a set number of rounds Freeloop stops, and says that the check still fails.
- In an AFK run, an issue is done only when its file says so and the check passes. One that still fails after the last round is a failed issue, and the run winds down as it does today.
- Each result is recorded in the transcript: the command, passed or failed, how long it took and which round it was.

## User stories

- As someone who works with an agent, I want "done" to mean that the tests pass, so that I do not have to ask for it each time.
- As someone who starts a run in the evening, I want no issue built on one that fails its tests, so that the morning's branch can be used.
- As someone who pays for the turns, I want a limit on the rounds, so that an agent that cannot fix a test does not go on all night.
- As someone who uses several agents, I want the same check for all of them, so that it does not depend on what each agent offers.
- As someone who wants to improve how agents work, I want every result recorded, so that it can be counted.

## Decisions

The user agreed to 1, 2, 3, 5 and 6 on 2026-12-24, and later that day took the recommendations that are now 8 to 15. 4 is what they mean for an AFK run, and 7 follows from a rule that stays as it is.

1. **Freeloop runs the check, not the agent.** An instruction to run the tests is usually followed; a program that runs them always does. LangChain found that the most frequent failure of its own coding agent was to read its code again, find it fine and stop (2026-02-17).
2. **A failure goes back to the agent by itself,** with the output, since that is what the user would do by hand.
3. **There is a limit on the rounds.** A check that fails for a reason the agent cannot change would otherwise never end.
4. **In an AFK run the check decides with the file's status.** The status alone is the agent's word.
5. **The result is recorded,** and this comes before the log analysis (`log-analysis.md`), which needs it to measure anything.
6. **It works the same for every agent (HRN-001).** It lives in the engine, where a turn ends, and not in the built-in loop. Nothing in the interface depends on the agent.
7. **An agent or a repository cannot switch it on or change it unseen.** The command runs in the session's environment and, when it comes from a project's files, only once approved, as worktree scripts do (SEC-006, SES-016).
8. **The check is a setting of its own, not a hook event.** Any exit code but 0 is a failure. Under the hooks' contract only 2 blocks, so `go test`, which fails with 1, would need a script around it, and a hook's 30 seconds are too short for most tests.
9. **It is set per project, in the app or in a trusted project's `.freeloop/`,** as worktree scripts are. The AFK dialog offers the test commands it already finds in a project.
10. **Whether files changed is read from the checkpoint taken before the turn.** An external agent's shell commands change files without reporting an edit.
11. **Three rounds, changeable per project.** A round is the agent's next turn after a failed check.
12. **The message says what to do about a failure that is not the agent's:** report it, and not repair it. The limit does the rest.
13. **A check may take 10 minutes,** the hooks' maximum, changeable per project. One that runs out of time is reported and not sent back.
14. **On wherever a project has a check,** with a switch in the session's settings.
15. **A message the user queued goes first,** with the failed check's result added to it.

## How it is tested

- **Engine, with the scripted provider, through the public calls:**
  - a turn that changed a file runs the check once, and a passing check ends it;
  - a failing check sends its output back, and the next round's pass ends the turn;
  - the limit is reached: no further message is sent, and the session says that the check still fails;
  - a turn that changed nothing runs no check, and neither does one that was cancelled or ended in an error;
  - Stop during the check stops the check and sends nothing;
  - a message the user queued is not lost;
  - a project's check that is not approved, or changed since, does not run;
  - an AFK issue marked done whose check fails is not done, and its run winds down;
  - the same tests pass with the reference ACP agent in place of the built-in one.
- **Transcript:** the result's event is valid against the schema, and a replay shows the same as the live session.
- **`make check-app`:** on the demo provider, a check that fails once and then passes, seen in the conversation.
- **People:** one AFK run on a real project with a real model, with what the rounds cost written down.

## Out of scope

- Writing tests for a project that has none.
- Noticing that an agent weakened a test to make it pass. The review reads the changes and may see it.
- Checks after every edit; `post_tool_use` hooks can do that today.
- Judging the result with a second model. That is the review (HRN-018, WFL-006).
- Checks in continuous integration.

## Open questions

Two came up while slicing. The issues named follow the recommendation unless the user says otherwise.

1. **Does a merge session's check decide its merge?** A run counts a merge from git alone (`parallel-afk-runs.md`, decision 7). Recommendation: yes, a merge whose check still fails after the last round is a failed merge, since later issues start from it (issue 167).
2. **Does a helper's turn run the check?** Helpers work side by side in their parent's folder, so each would be sent after the other's unfinished work. Recommendation: no; the parent's next turn runs it when a helper changed files (issue 169).
