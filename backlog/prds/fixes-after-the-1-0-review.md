---
title: Fixes after the review of 1.0.0, as 1.0.1 and 1.0.2
status: open
---

## Problem

A review of 1.0.0 at 8e87846 (2026-12-05) found defects that make the app weaker than it says it is. The user who relies on them pays as follows:

- A path they protected can be read by a sandboxed shell command, with no question asked.
- A session of the built-in agent can hang for good while compacting, and hangs again after a restart.
- An external agent's permission request can wait with no card in its session; only the Attention view can answer it.
- `y`, `a` or `n` can decide a request the user has scrolled away from and never saw.
- A reached budget does not hold when spend cannot be read, or after an expensive session is deleted.
- A `.deb` copy started from inside another app's AppImage would overwrite that app on Update.
- Long sessions on models with an unknown context window fail at the provider's limit and stay failed.
- Several documents contradict the release, where a reader checks its claims.

## Solution

Two releases, no new features.

**1.0.1, a security and correctness patch:**

- Protect path and every path deny rule hold for sandboxed commands: the file itself, each spelling through a symlink, names with glob characters, and renames of the path or a folder above it.
- Compaction always ends. When shortening tool results is not enough it leaves out the oldest messages and says how many; Stop works throughout.
- Every permission request has a card in its session, also in transcripts already on disk, and what the app did for the agent shows as a tool call.
- Approval keys answer only a card on screen. A request out of view shows a "Permission needed ↓" control that scrolls to it.
- The queue and AFK runs hold when spend cannot be read, and say that is why.
- The Linux updater replaces an AppImage only when this copy runs from it.
- The documents agree with the release.

**1.0.2, robustness:**

- A context overflow from the provider compacts and retries once, also when the model's window is unknown; `/compact` works with no window.
- A deleted session's spend stays in its profile's budget and its subscription's value.
- The Board prices a run without re-reading transcripts.
- Ollama requests time out when the server goes silent.
- A read is judged on the path that is opened.
- A failed `git status` keeps the last good state.
- An unreadable agent settings file in an untrusted project counts as one with hooks.
- The MCP registry fetch does not follow redirects to private addresses.
- A session moves in the sidebar only at a turn's boundaries; the sidebar's per-frame cost no longer grows with the square of the session count.
- Search results show for every query; palette commands, stages and rewind do not replace a typed draft; a suggestion does not leave an idle session "running".

## User stories

- As a user who protected a file, I want no command of any agent to read it, sandboxed or not, so that Protect path means what it says.
- As a user of a small local model, I want compaction to finish or fail with a message, so that a session is never lost to a hang.
- As a user running an external agent, I want its request to appear where I am looking, so that I do not wait on a session that waits on me.
- As a user typing while an agent works, I want my keys never to decide something I have not seen.
- As a user with a budget, I want it to hold when the numbers are missing or a session is gone, so that the limit is a limit.
- As a Linux user, I want Update to touch only Freeloop.
- As a user of an OpenAI-compatible endpoint, I want a long session to continue past the context limit.
- As a user with many sessions, I want rows to stay still while I reach for one.
- As a reader of the README, I want its claims to match the security document.

## Decisions

1. **Three parts.** 1.0.1 holds what breaks a stated guarantee or hangs a session; 1.0.2 what has a workaround or needs more design; the refactors get their own PRD. Reason: 1.0.1 stays small enough to review carefully and ship within days.
2. **Protect path: fix the translation, not the stored rule.** The sandbox pattern for a deny rule is made to agree with the broker's path matching, so rules users already have hold without a migration. Denied paths and their parent folders inside the project are added to the confinement's no-move list, as `.git` is. Accepted cost: a sandboxed command can no longer rename a folder that holds a protected path.
3. **Missing card: both sides.** The ACP client announces a tool call before it asks the broker on the agent's behalf and completes it after, as its form path does. The transcript fold makes a card for any permission request with no tool item. Reason: the engine alone leaves early-asking agents and old transcripts broken; the window alone leaves a question with no record of the action.
4. **Approval keys need a visible card.** Visible means inside the conversation's visible area and not in a collapsed tool card. The grace period starts when the card becomes visible and is tied to the request's ID, not the element. An unseen request gets a "Permission needed ↓" control that only scrolls. A key pressed while the card is visible and focus is elsewhere in the pane still answers (GUI-017).
5. **Compaction.**
   - 1.0.1: the fit step picks only results not yet cut and ends when a pass changes nothing; then drops oldest messages, a call with its result, with a note of how many; then cuts a single oversized message's text; it checks for cancellation.
   - 1.0.2: provider overflow errors map to one neutral error; on it the loop compacts and retries once, fitting to half the failed history when no window is known; a second overflow fails the turn with a message naming the context limit setting; the size that overflowed is remembered for the model for the session; `/compact` uses the same halving.
   - No guessed default window: the overflow error is the provider's real number.
   - Whether the Ollama adapter must send `num_ctx` is checked against Ollama's documentation first and fixed only if true.
6. **Budgets.**
   - 1.0.1: when spend cannot be read, the queue starts nothing and an AFK run starts no next issue; the task shows "Waiting: spend could not be read"; the next pass retries.
   - 1.0.2: each usage row stores the profile and agent active when it was written (not the session's last ones); a migration fills existing rows from sessions that still exist; a rebuild from transcripts fills the same columns. Rows of sessions already deleted stay unattributed, and the notes say so.
7. **Mechanical fixes, as listed under Solution.** Details that were settled:
   - The Linux updater trusts `APPIMAGE` only when the running program resolves inside `APPDIR`.
   - Ollama's stall timeout has a longer first-byte allowance for a loading model.
   - The hooks gate is checked at session start only.
   - The registry keeps redirects when the configured registry is itself local.
   - A read found to be outside the project goes back to the broker as an outside read.
   - A command puts its text in the message box only when it is empty, or asks first; a mode command leaves the draft alone.
8. **Sidebar order.** A session moves to the front when it is prompted, when its turn ends, and when it starts waiting for the user; ⌘1 to ⌘9 follow that order. Reason: those are the moments that matter, and a timer would still move rows under the pointer.
9. **Documents (1.0.1).**
   - Windows was run on 2026-12-01 (RISKS P-03, SECURITY).
   - Goose is pinned and passes (VISION).
   - The roadmap no longer says the help omits New harness.
   - The outbound list gains the Git for Windows download and the npm registry, eight in all (README, privacy help, CLAUDE.md).
   - The AppArmor step for Ubuntu 24.04 is in the README and the notes.
   - OQ-061 is closed with what 1.0.0 does, or stated as a known gap.
   - The checklist keeps its file name and its title says it is the record for 1.0.0.
   - The README's headline becomes: nothing Freeloop runs for an agent happens without the user's policy; what an external agent does in its own process is held by the sandbox, not the broker.
   - CONTRIBUTING says code contributions are not open yet and no date is set.
   - The release notes' sentence on other users stays.
10. **Gates before the 1.0.1 tag.**
    - Each fix has a test that fails without it.
    - `make lint`, `make test` and `make check-app` pass.
    - The sandbox fix is shown in a real `sandbox-exec` on a Mac and in bubblewrap in CI's Linux job.
    - The Linux updater is covered by a unit test, with no VM session.
    - One real copy of 1.0.0 is updated to 1.0.1 through the app on the user's Mac before it is published as latest.
    - A dry run of the commit passes, then the tag with the owner's approval of the `release` environment.
11. **1.0.1 is signed with the new key only.** A beta, which trusts only the first key, cannot update to it in place; the notes tell beta users to download it. Reason: the first key's secret is readable from any branch and should sign nothing more.
12. **How the work runs.** One backlog issue per fix, each saying whether an agent may do it unattended. 1.0.1 in three waves of sub-agents in separate worktrees, grouped so none share files:
    - Wave 1: Protect path, the compaction hang, the Linux updater, the documents.
    - Wave 2: the missing card, budgets holding on error.
    - Wave 3: the approval keys and the scroll control.

    Every diff is reviewed before merging, the two security fixes also attacked by hand. CI is green between waves. 1.0.2's issues are written now and started on the owner's word.

## How it is tested

- **Deny rules in the sandbox:** one table of rules and paths run through the broker's matcher and the compiled sandbox pattern, which must agree; it starts with a single file, a folder, a symlinked spelling and a name with `[`. On a Mac, a real sandboxed `cat` of a protected file and a rename-then-read both fail.
- **Compaction:** a history whose text alone exceeds the budget returns within a bound, fits, and notes what was left out; a cancelled context ends it. For 1.0.2, a scripted provider that answers with an overflow sees one compaction and one retry, then a clear failure.
- **Permission cards:** the fold, given a request with no tool item, yields a waiting card, live and on replay. The reference ACP agent writing a file unasked produces a tool call, a request, and a completed call. The app check answers such a card from the session.
- **Approval keys:** the visibility rule and the per-request grace as pure functions; the app check scrolls up, triggers a request, presses `y` and finds nothing decided, then uses the control and answers.
- **Budgets:** with the usage read failing, the queue and an AFK run start nothing and name the reason. For 1.0.2: reach a profile budget, delete the session, the budget still holds; a hand-off session charges each profile its own part.
- **Linux updater:** a pure function over the program's path, `APPIMAGE` and `APPDIR`.
- **1.0.2's others:**
  - The small-reads test covers the Board and the issue detail.
  - A silent Ollama stand-in ends the turn with a timeout.
  - A file swapped for a link between check and read is refused or asked about.
  - A failing git keeps state and later commits are still attributed.
  - An oversized settings file refuses an untrusted project.
  - A registry redirect to loopback is refused.
  - The session order is a pure function over events.
  - Search and draft behaviour run in the app check.

## Out of scope

- The refactors (splitting the engine package, generating the Wails service layer, breaking up the two largest components, component tests): their own PRD.
- New features, and requirement changes these fixes do not touch.
- Recorded as known, not fixed:
  - The two-rename window of the Mac and Windows update swap.
  - A restored database copy bringing back deleted sessions and trust.
  - An at-rest session's last turns missing from usage after a power loss.
  - The release job's shared artifact namespace.
- Backlog issues marked "verify first", in neither release:
  - Middle-click on an agent-written link.
  - A truncated tool call on the Responses adapter.
  - The token optimizer's read-only shortcut.
  - A lost transcript line leaving a tool call unanswered.
- The first-run guide's gaps (Keychain warning, the demo's place, the trust checkbox not listing hooks): a separate small PRD.
- Signing and notarising the Mac build (OQ-057, closed).
- The first key's repository secret, kept by the owner's decision.
- A native Windows sandbox (OQ-044).

## Open questions

- When code contributions open: no date was given; CONTRIBUTING says none is set until one is.
- Whether Ollama needs `num_ctx` sent: to be checked in 1.0.2 before any change. *Checked 2026-12-06: it does; the adapter sends it (issue 112).*
- Which shipped agents make unannounced file or terminal requests in practice: not verified; the fix does not depend on it.
