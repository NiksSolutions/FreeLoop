---
title: A workflow that finds what to improve from the session logs
status: open
---

## Problem

Freeloop records every session: each tool call, approval, error and ended turn. The Activity, Approvals and Efficiency tabs show the numbers (GUI-021), but nobody turns them into work. What to improve is chosen from what the user happens to remember, and afterwards nothing shows whether a change helped.

A first count over one user's 20 remaining sessions on 2026-12-24 took under two seconds and showed, among other things:

- 23 of the built-in agent's 45 failed calls had one cause: writes to a cloud storage folder that the system refused. The agent was told only "operation not permitted".
- All 303 questions put to the user were allowed, 123 of them in under 3 seconds.

These are hints and not proof: one user, few sessions, and almost none of them work on Freeloop itself.

## Solution

A second workflow beside "Plan, slice, run AFK", started by hand, with five steps:

1. **Count.** Freeloop counts the most frequent problems in the logs, on the computer and without a model.
2. **Read.** An agent gets 10 to 20 excerpts of the biggest problem, and nothing else from the logs.
3. **Propose.** It writes up to three issues to the backlog, each with its evidence: how often, in which sessions, and what the count should be afterwards.
4. **Decide.** The user chooses what is built. The AFK run can then do it like any issue.
5. **Verify.** After the change, the same count and a fixed set of test tasks show whether it helped.

Projects are counted, but their text is not read unless the user allowed it.

## User stories

- As the one who builds Freeloop, I want to see the most frequent problems with their evidence, so that I work on what costs most and not on what I remember.
- As someone who works for clients, I want their projects counted and never read, so that no client's text goes to a model for this.
- As someone who decides what is built, I want proposals and not changes, so that nothing changes without me.
- As someone who made a change, I want the same count before and after, so that I know whether it helped.

## Decisions

The user agreed to the first eight on 2026-12-24. The last follows from a rule that stays as it is.

1. **Counting comes first and uses no model.** It is fast, free and the same each time, and most of the logs never need reading.
2. **The agent reads excerpts of one problem only,** 10 to 20 of them. Whole transcripts would be costly and hold far more than the question needs.
3. **At most three issues each time,** each with its evidence, so that the backlog stays short enough to act on.
4. **The workflow changes nothing by itself.** The user picks what is built.
5. **Client projects are counted and never read.** Excerpts go to a model's provider, and a client's text does not belong there for this purpose.
6. **About once a month is enough,** started by the user like any workflow (WFL-002). With this few sessions, a week shows little that is new.
7. **A change is judged by the same count and by test tasks,** 10 to 20 real ones. The count alone can fall because the work was different.
8. **The check at the end is built first** (`check-at-the-end.md`). Until its results are in the logs, nothing says whether the work was right.
9. **Freeloop makes the count and hands over the excerpts; the agent does not open the logs.** The app's data folder stays closed to agents' file tools in every mode (SEC-013), and nothing leaves the computer but the excerpts the agent's provider gets (NFR-PRIV-001).

## How it is tested

- **The count, on made-up transcripts with known problems:**
  - it finds each kind of problem with the right number, and the same numbers twice;
  - errors that differ only in a path, a name or a number are one problem;
  - a denied or cancelled call is not a failure, and a fork's copied events count once, as in GUI-021;
  - its result holds no message text, command or path.
- **The excerpts:**
  - none comes from a project the user has not allowed;
  - at most 20, all of the chosen problem, each naming its session;
  - known secrets are removed.
- **Engine, with the scripted provider:** the workflow's steps from the count to three issues in the backlog, and a fourth refused.
- **People:** one round on real logs, with one proposal built and counted again.

## Out of scope

- Reading all transcripts, or searching them for patterns with a model.
- Sending counts or logs anywhere. There is no telemetry.
- Changing rules, profiles, instructions or code by itself.
- Judging which model is better or cheaper (GUI-039, GUI-040).
- New charts. The usage page's tabs stay as they are.
- The two problems the first count found. They are small and can be fixed without this.

## Open questions

Each with a recommendation; none is decided.

1. **For whom is it?** Someone who does not build Freeloop has no use for issues about Freeloop, but could improve their own project's rules, instructions and checks. Recommendation: the count goes into the app for everyone, and the workflow starts as a file of the user's own. It ships with the app only once it has proved useful.
2. **How does Freeloop know which projects may be read?** Recommendation: none may, until the user ticks it for that project. A list of forbidden ones would miss the next client.
3. **Does the user see the excerpts before the agent gets them?** Freeloop removes the secrets it knows, not every secret (SECURITY.md, Limitations). Recommendation: yes, with each one removable.
4. **How does a stage get the count?** A workflow's stages can only send a prompt, start the AFK run, review or clean up. Recommendation: a new placeholder for a prompt's template, which the engine fills, rather than a new kind of stage.
5. **Which problems are counted first?** Recommendation: failed calls grouped by cause, the same call failing repeatedly in a turn, checks that failed or ran out of rounds, turns that ended in an error, stuck sessions, and questions always allowed.
6. **How are the test tasks run?** Comparing profiles (HRN-016) runs one task on several profiles of the same build. A change to Freeloop itself needs the same tasks before and after it. Recommendation: choose the tasks first, run them by hand on both builds once, and automate only if that was worth it.
7. **What about deleted sessions?** Their counts are kept but their text is not, so they can be counted and never read. Recommendation: accept that.
