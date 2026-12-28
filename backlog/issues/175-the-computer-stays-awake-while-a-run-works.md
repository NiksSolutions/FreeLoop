---
title: The computer stays awake while a run works
status: done
type: afk
blockedBy: [172-a-run-waits-out-an-account-limit]
---

## What
From the review of 2026-12-26, at aad89d6 (WFL-005, GUI-052), read in the code and not tried.
- **Only the phone feature keeps the computer awake** (`stayAwake` in `cmd/freeloop/phone.go`): while the phone server listens, with "Keep this computer awake" on, which it is not unless the user turned it on. Without the phone a run stands still once the computer goes to sleep. On a Mac, App Nap can also slow a hidden app; only the phone server holds it off.

## Acceptance
- While a run works, the computer does not go to sleep by itself, on all three systems, with the phone feature on or off. On a Mac, App Nap does not slow the app either.
- This holds too while a run waits for a limit that resets within six hours. It does not hold while the run is paused or waits only for the user; then the phone's setting decides, as today.
- It ends with the run, and when the app quits.
- A switch in Settings → Workflows, under "Sessions for AFK runs", turns it off.
- The run's dialog says that the computer stays awake, and that closing the lid still puts it to sleep.
- A test decides for each state of a run and each setting whether the computer is kept awake. The help says it in English, German and Dutch.

## Notes
- That this is on unless the switch turns it off is decided (OQ-071, 2026-12-26).
- `KeepAwake` and `NoNap` exist for each system (`internal/platform/*/awake.go`), so nothing new is needed there. What decides moves out of `phone.go`, with one hold for both reasons.
- Not checked: whether an agent, such as Claude Code, keeps a Mac awake by itself while it works.

## Done
Built 2026-12-28 (`internal/engine/awake.go`, `cmd/freeloop/awake.go`).
- A run in which one session asks and another works keeps the computer awake; once all wait for the user, or for a session that does, it does not.
- App Nap is held off for a run also with the switch off, since that does not keep the computer awake.
- A task that waits for room no longer names a limit that has reset meanwhile.
