---
title: A failed check goes back to the agent
status: done
type: afk
blockedBy: [163-a-check-runs-when-a-turn-ends]
prd: check-at-the-end
---

## What
A failed check's output goes to the agent as its next message, marked as coming from the app, and the agent goes on. When it ends again the check runs again. After three rounds Freeloop stops and says that the check still fails.

## Acceptance
- A check that fails once and then passes takes one more turn, and the second pass ends it.
- The message holds the command and the end of its output, and says to report, not repair, a failure that is not from the agent's own changes.
- The conversation shows the message as the app's and not as the user's, live and on replay.
- After the last round no message is sent, and the session says that the check still fails.
- The number of rounds can be set per project; 0 only shows the result.
- A message the user queued during the turn or the check goes first, with the failed check's result added to it, and starts the rounds anew.
- A check that ran out of time, could not start or was stopped sends nothing.
- Stop during a round ends the rounds.
- The rounds are compared with the files as they were before the user's message: a round that changes nothing still runs the check.

## Notes
- PRD decisions 2, 3, 11, 12 and 15.
- A round is a paid turn. What holds back a turn today, such as a reached budget or account limit, must hold back a round too.
- How long a check may take becomes a setting here, beside the rounds (decision 13).
- The result event of issue 163 gains the round.

## Done
- `sendBack` in `internal/engine/turncheck.go` decides under the session's lock what a failure does, together with the prompt and the context of the turn that follows, so the session is never idle between two rounds and Stop always reaches one.
- `turn_check` gains `round`, `rounds`, `sent` (`round`, `message`) and `held`. "Finished" is said once, at the last result: the notification, the unread mark, the sidebar, the phone and `freeloop prompt` all ask whether the check is over.
- The rounds are counted since the user's message. A report of helpers does not start them anew: an agent that starts a helper in every round would otherwise never end.
- A message that waited gets the failure as a note for the model, as the optimizer's is given; the card says that it went with it. That turn is compared with the files as before the failure's, so its check runs also when it changes nothing.
- A round is held back by what holds back the queue. Nothing sends it later: carrying on after a limit is work of its own.
- The time limit goes up to 120 minutes, above the 10 every other command has (`ExecSpec.Longest`). In a container a command killed for its time now reads as out of time and not as exit code 137, for the agent's commands too.
- Rewinding to or forking from a message the app wrote no longer puts its text into the message box, and an export names Freeloop as its author.
- `checkrounds_test.go`, for the built-in agent and the reference ACP agent where they differ. Not tried with a real model.
