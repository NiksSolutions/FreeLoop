---
title: The app check and the help cover helpers
status: open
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
