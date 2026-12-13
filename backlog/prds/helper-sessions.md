---
title: A session's agent starts and steers helper sessions (HRN-023)
status: open
---

## Problem

Someone who runs many sessions wants an agent to hand parts of its work to others: a review to a second agent, a search through the code to a cheap model, three independent changes to three workers. Freeloop has half of this as subagents (HRN-014): the built-in agent's `task` tool starts a child session, linked to its parent, nested under it in the sidebar, archived with it, its use counted with the parent's work.

What it costs today:

- **External agents have none of it.** Claude Code, Codex and the rest cannot reach the engine, so the agents most people run cannot start a helper the app knows about. What they start by themselves is outside the app's policy view and its bill.
- **A subagent is one prompt and one answer, with the parent blocked.** No second message to the same helper, no several at once, and the helper's agent is stopped when it answers.
- **It is always the parent's own agent**, nothing caps how many start, and what the user allowed the parent for the session does not hold for the helper, which asks again.

## Solution

Any agent in a session can start helpers, send them more, wait for them and stop them.

- A helper starts in the background: the parent goes on working, may start more, and waits for their answers when it wants them. A helper's answer comes back as text; the helper stays, so the parent can send it a follow-up.
- A helper that ends or needs the user while its parent is idle is reported into the parent's conversation as the parent's next turn.
- The parent may name a profile for a helper, so Claude Code can hand a review to Codex or to a local model. Without a name the helper is the parent's own profile.
- Starting a helper asks, on a card like a command's: which agent and model it would be, and what it is told. "Always allow in this session" and rules apply. Everything the helper then does passes the broker as its own session.
- A helper works in the parent's folder and is never in a looser mode than the parent.
- The parent's panel lists its helpers with their state; a helper's request in Needs attention names the parent; the session's cost includes its helpers.

The built-in agent gets this as tools. External agents get the same through an MCP server the app gives each of their sessions.

## User stories

- As someone using Claude Code in Freeloop, I want it to hand work to helpers the app knows, so that their approvals and cost are where every other session's are.
- As someone with several agents, I want one agent to ask another for a second opinion, so that I do not copy text between sessions.
- As someone watching the bill, I want to see a helper before the first one starts and a cap on how many work at once, so that an agent cannot multiply itself unseen.
- As someone who allowed a run its commands, I want its helpers to have the same, so that an unattended run does not stop at a question I already answered.
- As someone who comes back to a session, I want to see which helpers it started, what state each is in and open them, so that I can follow what happened.

## Decisions

1. **Helpers run in the background, with a wait** (user, 2026-12-12). Start returns at once; a wait returns when the named helpers, or any, have settled: turn ended, failed, or waiting for the user. A wait has a timeout and then says who still works, so an agent's tool call never hangs for hours. Blocking only, as `task` is, was not chosen: helpers would run one after another.
2. **A helper may be any profile** (user, 2026-12-12). The parent names it; none named is the parent's. The start tool's description lists the profiles. The existing form in which the user chooses the helpers' model and mode (`configure_subagents`) stays.
3. **Starting a helper asks through the broker and can be allowed by rule** (user, 2026-12-12). The engine makes the request on the parent's session, so the card is the same for every harness (SEC-003, HRN-001). The built-in `task` tool started without one until now; it asks too from here on.
4. **A helper works in the parent's folder** (user, 2026-12-12): its worktree when it has one. Helpers see the parent's uncommitted work, which a review needs. Two helpers editing the same files can collide; the tools' descriptions say to give them separate files. A worktree per helper would need merging back, which is the AFK run's machinery.
5. **One engine service, two ways in.** Start, send, wait, list and stop live in the engine. The built-in harness exposes them as tools; external agents get them from an MCP server the app passes in `session/new`, a small program of the app's own that forwards to new methods on the local socket. The GUI special-cases neither (HRN-001). MCP servers at session start are the only way ACP gives an agent tools.
6. **The socket's helper methods take the calling session and check ownership:** a session steers only its own helpers. The socket stays the user's (SECURITY.md): the methods add nothing a process running as the user could not already do with `sessions.create` and `sessions.prompt`.
7. **A helper's mode is the parent's or tighter;** unattended only where the user chose it for the session's helpers; under a parent that plans, a helper only reads. As HRN-014.
8. **The parent's session rules are copied to a helper when it starts,** so what a run allowed its sessions holds for their helpers. Project, profile and environment rules reach it as they reach any session.
9. **Limits:** `sessions.helpersAtOnce` in `config.yaml`, 4 working per parent by default; no start while a budget holds the helper's profile. A refused start tells the agent why. A helper cannot start helpers.
10. **What a helper did is recorded in the parent's transcript** as an event (started, settled, reported), so the panel's list is a fold over events like everything else, and a restart neither loses a report nor gives it twice.
11. **`task` stays,** as start-then-wait over the same service, so profiles that list it keep working. Sessions' titles say "Helper: …"; the interface says helper where it said subagent.
12. **A session with helpers still working counts as running for the queue and an AFK run,** so a run does not review an issue while its helpers work; an issue's helpers count in the run's cost with the issue.
13. **Not in a Docker environment at first.** Neither the app's program nor its socket is in the container, so an external agent there has no helper tools. The built-in agent's are unaffected.
14. **A helper may ask the user questions,** as any session may (user, 2026-12-12): its forms and approvals are in Needs attention with the parent named. Refusing forms in helpers, so that they ask the parent in their answer, was not chosen: the parent could only pass the question on.
15. **A parent whose turn ends with helpers still working says so in a notice naming them** (user, 2026-12-12); each report then follows as a new turn.
16. **Working helpers do not count against the queue's limit** (user, 2026-12-12), as subagents do not today: a queued parent waiting for queued helpers could hold the queue. The cap per parent is the guard.

## How it is tested

- **Engine, with the scripted provider, through the helper service's calls:**
  - two helpers of one parent work at the same time;
  - a follow-up reaches the same helper, whose second answer the wait returns;
  - a wait returns when a helper settles, when it waits for the user, and at its timeout with who still works;
  - an idle parent gets a settled helper's report once as a turn, also after the app was stopped and started;
  - a start asks; allowed for the session it does not ask again; denied, the agent is told;
  - a start over the cap or under a held budget is refused with the reason;
  - a helper on another profile runs that profile's agent and model;
  - a planning parent's helper only reads; a helper is never in a looser mode than its parent;
  - a helper has the parent's session rules;
  - a helper has no helper tools;
  - a session cannot send to, wait for or stop a helper that is not its own;
  - a queue task and an AFK issue with a working helper are not done yet.
- **External agents:** the reference ACP agent starts a helper and waits for it through the app's MCP server and the socket; the server is listed in its `session/new`.
- **Frontend, `node --test`:** the helper event folds into the panel's list with each helper's state.
- **`make check-app`:** a demo session starts two helpers, the panel lists them, their answers arrive in the parent.
- **People:** Claude Code handing work to a Codex helper on a real project. Recorded as not tried until done.

## Out of scope

- A worktree of its own per helper, and merging a helper's work back.
- Helpers of helpers.
- A helper in another project or on another machine.
- Sending to a helper while its turn runs so that it changes course mid-turn: a follow-up waits for the turn's end, as every prompt does.
- Helper tools for an external agent in a Docker environment.
- Helpers on the phone beyond their approvals, which it already shows.
- A model-set role for helpers.

## Open questions

None open. **How does each external agent ask permission for an MCP tool?** was answered on 2026-12-13 (issue 140) from the pinned adapters' code: Claude Code's (`@agentclientprotocol/claude-agent-acp` 0.99.1) asks about every MCP tool call and marks the question `_meta.claudeCode` with `toolName` (`mcp__<server>__<tool>`) and `mcpServer.name`; Codex's (`@agentclientprotocol/codex-acp` 2.5.0) asks only when Codex wants an MCP call approved, forwarding Codex's elicitation as a permission request marked `is_mcp_tool_approval`, for a tool call it reported before as `mcp.<server>.<tool>`. Both marks are the adapter's, not text the model wrote. So the ACP client answers such a question about one of the app's own helper tools through the broker as a think call, which a deny rule for `mcp__freeloop_helpers__*` still refuses, and the engine's card is the one the user sees. Gemini CLI, OpenCode and Copilot mark neither: there the user is asked twice, once for the agent's tool call and once on the engine's card.
