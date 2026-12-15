---
title: Try the phone on a real iPhone over Tailscale
status: done
type: human
blockedBy: []
prd: sessions-from-the-phone
---

## What
In a rebuilt app, with Tailscale on the Mac and the iPhone, set up the phone as Settings → Phone says, pair the iPhone over cellular, add the app to the home screen, close Freeloop's window and work a real session from the phone.

## Acceptance
- The shown `tailscale serve` command works as given, and the page offers the computer's tailnet name.
- Pairing from the link works, and the computer asks before the phone gets in.
- In the app added to the home screen the phone is still paired, or pairs again there; which it was is written into this issue.
- A Claude Code request is allowed from the phone and the agent goes on; the desktop shows "From the phone".
- A message sent from the phone reaches the session; Stop stops a running turn.
- With the window closed the app keeps answering; with "Keep this computer awake" on, the Mac does not sleep while the session works.
- Removing the phone in Settings signs it out at its next request.
- The passkey (OQ-052, issue 086): pairing ends with the iPhone asking for Face ID to add a passkey for the tailnet name, in Safari and in the home-screen app, and Settings → Phone then says the phone has one; a phone paired before 2026-11-25 is asked to add one on its first screen. Then, 18 hours or more after the last Face ID, allowing a request and sending a message each ask for Face ID first and then go through; within the 18 hours they go at once. Whether iOS asks from the tap without a second tap, and what the Passwords app shows for the passkey, is written into this issue.

## Notes
- Needs a person, an iPhone and Tailscale on both.
- Anything that goes wrong becomes an issue of its own.
- 2026-11-22: the user set it up with Tailscale on this Mac and an iPhone and paired it; it works in the phone's browser. Found: the conversation did not fit the phone and read unlike the desktop (issue 057), and pictures could not be sent (issue 058); both built the same day. On the new layout, the newest message slipped under the message box with the keyboard open (issue 059), also built that day. The rest of the acceptance is still to be run.
- 2026-11-23: messages sent from the phone reach the session and say so ("From the phone (iPhone)"); a picture sent alone from the phone reached Claude Code (issue 058). After a night, Tailscale on the Mac was stopped and the home-screen app showed only a white page: Tailscale must stay connected (and start at login) on the Mac. Two phones named "iPhone" are paired; the home-screen app paired again, as it keeps storage apart from Safari (issue 026): one phone is the app in Safari, the other the home-screen app. The white page now says the computer is out of reach (issue 060).

## Done
2026-12-15: the user works sessions from the phone from time to time, on this Mac and on a work Mac, which is what this issue tried. The acceptance lines were not each written down; what went wrong on the way became issues 057 to 060 and 086. Push on real phones is issue 030, Windows and Linux issue 032.
