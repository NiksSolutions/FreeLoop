---
title: A session's settings in one tab
status: done
type: afk
blockedBy: []
prd: session-settings
---

## What
The session panel's Info tab becomes Settings, in five groups: Runs on, Permissions, Folders, Tools and Details. It shows everything the session was made with and runs with now, and changes what can already change: model and effort, mode, and the session's rules (the Approvals tab keeps its list too). Profile and harness offer "Continue with…". Folders shows the session's one folder, Tools the environment, MCP servers and skills the session has, each linking to its Settings page. Details holds the rest of what Info showed.

## Acceptance
- The tab lists harness, profile, provider, model, effort, mode, optimizer, workflow, tags, environment, folder, worktree, branch, base commit, ports, usage and IDs, each as the session's events have it now.
- Changing the model, effort or mode in the tab changes it as the composer's controls do, and the composer shows the change, and back.
- For an external agent, after its model is switched through the agent's options, the header, the sidebar and the tab show the new model (today they show the profile's).
- An effort change reaches the sidebar's session list (today `effort_changed` is not folded there).
- Profile and harness each have "Continue with…", opening what the More menu opens.
- MCP servers and skills listed are the ones the session gets: for the built-in agent those enabled now, for an external agent those it started with.
- `make check-app` opens the tab, changes mode and effort there, and finds them beside the composer.

## Notes
- GUI-055 in REQUIREMENTS.md ("A session's settings in one place"), with the accept line from here; GUI-007 points to it.
- The settings come from the Session the window folds from events (`eventBatch.ts`), not from `panelData`. The engine has no event for how a session was made; the row holds it.
- The tab's name and groups in en, de and nl.

## Done
2026-12-02. `SessionSettings.tsx` (rows from `sessionSettings.ts`) replaces Info, drawn as the app's gear: "Settings" pushed the tabs under the close button in a narrow panel, and "Einstellungen" more. Model, effort and agent options use the composer's own `useSessionOptions`/`OptionSelect`, the mode its `ModeSelect` (split out of `SessionControls.tsx`). Continue with… opens More actions. Tools uses a new `Engine.SessionTools`: an external agent's servers and skills as it started (`runtime.agentTools`), the built-in agent's as they are now. The stale model: `config_option_update`'s model option now sets the row's model in the store (append and rebuild) and in the window's fold, as it already priced the agent's turns; the window folds `effort_changed` too. The app check seeds "Check settings" on Demo small first, so it takes no other session's place among the recent ones an empty pane offers.
