---
title: The app check and the help cover the check
status: done
type: afk
blockedBy: [165-a-projects-own-check-waits-for-approval, 166-switch-the-check-off-for-a-session, 168-the-run-dialog-offers-a-check, 169-helpers-leave-the-check-to-their-parent]
prd: check-at-the-end
---

## What
`make check-app` runs a session whose check fails once and then passes, and the help explains the check.

## Acceptance
- A check-app step: a demo session changes a file, the check fails, its output goes back, and the next one passes, all seen in the conversation.
- A check-app step: an AFK run on the demo provider with a check, to an issue ready for QA.
- The help says what a check is, where to set it, the rounds, how to switch it off and what it cannot tell, in English, German and Dutch.
- REQUIREMENTS.md has HRN-024 as built; ROADMAP.md says where it lives and what was not tried.

## Notes
- The demo provider needs a line that makes its agent change a file so that a check fails and then passes, as it has lines for other steps.
- `make help-shots` if a screen a help page shows changed.

## Done
- The demo agent writes a wrong answer for a prompt starting `[check]` or an issue saying "Its first answer is wrong.", and the right one when told of the failed check (`scripted.CheckPrompt`, `CheckMarker`, tested in `internal/engine/checkdemo_test.go`).
- Two app-check steps on a project of their own, whose `make test` says whether the answer is right. A run's dialog offers that command, and its issue is ready for QA after a check that failed and one that passed. A session shows the same in its conversation, its Settings tab switches the check off and on, and the new-session form names it.
- The help's Sessions and panes page has a section on the check with a picture of one that failed and then passed; the pages on workflows and on trusting a project say what it means there.
- The German texts called a turn "Zug" and the check's rounds "Runden", while the app calls a turn "Runde": the check's rounds are "Versuche" now.
