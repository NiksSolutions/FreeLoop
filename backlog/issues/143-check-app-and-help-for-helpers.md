---
title: The app check and the help cover helpers
status: done
type: afk
blockedBy: [140-external-agents-start-helpers, 142-helpers-in-attention-and-the-cost]
prd: helper-sessions
---

## What
`make check-app` runs a session that starts two helpers, and the help explains helpers.

## Acceptance
- A check-app step: a demo session starts two helpers, the start's card is answered, the panel lists both, and their answers arrive in the parent.
- The help's page on agents says what a helper is, how to allow or refuse them, the cap, and what is not there (Docker, helpers of helpers), in English, German and Dutch.
- REQUIREMENTS.md has HRN-023 with its acceptance and HRN-014 points to it; ROADMAP.md says where it lives and what was not tried.

## Notes
- The demo provider needs a line that makes its agent start helpers, as it has lines for other steps.
- `make help-shots` if a screen a help page shows changed.
## Done
- The demo agent starts two helpers on `[helpers]` (`scripted.HelpersPrompt`), waits for them and quotes what they said; `TestTheDemoStartsTwoHelpers` runs it in the engine.
- `make check-app` has "an agent starts two helpers and has their answers" in the session "Check helpers": each start's card answered, the sidebar nesting both, the Helpers tab listing both as done and told, and the answers in the agent's reply. The session is made first in `appcheck.sh`: made last, it pushed "Check beta" out of the six sessions an empty pane offers, which the panes step opens. A tab is found by its class, since its name is its label only where the panel shows icons alone.
- The Agents and profiles help page has a Helpers section in English, German and Dutch. It shows no screen, so `make help-shots` was not needed.
- `make check-app` passed whole on this machine, 701 checks, the terminal step included.
