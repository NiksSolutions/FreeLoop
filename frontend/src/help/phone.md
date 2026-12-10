# Your phone

Follow your sessions from your phone while you are away, over your own private network.

## What the phone can do

- See what needs you, and every session, live.
- Allow or deny a request once. Forms, plans, rules and settings wait for the computer.
- Send a message to a session, with pictures from your photos or pasted if you like, or stop its turn.

Messages and decisions from the phone say so in the session, with the phone's name.

## Set it up

1. In **Settings → Phone**, turn on **Answer my phone**. Freeloop then answers on a port of this computer only, and keeps running when its window closes.
2. Install Tailscale on this computer and on your phone, sign both in to the same account, and turn on HTTPS certificates in Tailscale's admin console.
3. Run the command the page shows once, in a terminal. It serves Freeloop on your tailnet only. The page ticks off what is in place (connected, HTTPS certificates, served) and says what is missing; once it is served, it shows how to stop it.
4. Choose **Pair a phone…**, scan the QR code it shows with your phone's camera (or open the address beside it on your phone), and confirm on the computer. If the page warns that nothing serves the address yet, do step 3 first: the phone cannot open it until then. Then add a passkey on the phone when it asks: answering requests and sending messages need one.

![Settings → Phone](phone)

On an iPhone, **Add to Home Screen** in Safari gives it its own icon; if it asks to pair again there, do so.

## Keeping it reachable

- {{The Mac must stay awake. **Keep this computer awake while a session works or waits for me** stops it sleeping when idle; a closed lid still sleeps it unless it is on power with an external display.|The computer must stay awake. **Keep this computer awake while a session works or waits for me** stops it sleeping when idle; closing the lid may still sleep it.|The computer must stay awake. **Keep this computer awake while a session works or waits for me** asks the system not to sleep when idle; closing the lid follows its own setting.}}
- Freeloop must keep running: closing its window hides it while the phone is on. Quitting stops it.
- Tailscale must stay connected, on the computer and on the phone. On the computer, turn on Tailscale's **Start on log in**, so it comes back after a restart. When the phone cannot reach the computer, it says so.
- Local-only mode turns the phone off, since your sessions would leave this computer.

## What stays private

- Freeloop answers only on this computer. Tailscale carries it to your phone, encrypted, and no one else's device can reach it.
- Only phones you paired, and confirmed on the computer, get in. **Sign out every phone** on the page ends them all, and the streams they have open, at once.
- Answering a request or sending a message from the phone asks for its passkey (Face ID, Touch ID or the phone's code) again 18 hours after the last time, so someone holding your unlocked phone can read and stop sessions but not act in them for long. A phone paired before passkeys is asked to add one; **Settings → Phone** lists which phones have one, and removing a phone removes its passkey.
- A phone's key is kept in the phone app's own storage and sent as a header, never as a cookie, so another page on the same Tailscale name never receives it, and it stops working under another Tailscale login or after 90 days unused. A phone paired with an earlier build is asked to pair again.
- A notification goes through your phone's push service (Apple's, Google's or Mozilla's), encrypted so that only that phone reads it, and holds only what happened and a session's ID. The push service learns that a message was sent and when. Local-only mode sends none.
- Commands that agents run can reach the port, like any on this computer, but get nothing there without a paired phone.
- Tailscale lists HTTPS certificates publicly, so the computer's Tailscale name becomes public.
