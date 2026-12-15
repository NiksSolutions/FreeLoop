---
title: "Verify first: an agent-written link activated without a click"
status: done
type: afk
blockedBy: []
prd: fixes-after-the-1-0-review
---

## What
Find out whether a middle-click or a drag of an agent-written link navigates the app's web view on each system, and stop it if so.

## Acceptance
- What happens in WebKit (Mac, Linux) and WebView2 is recorded here.
- If the view navigates: it no longer does, and a test or app-check step holds it.

## Notes
- `Markdown.tsx` keeps a real `href`; the engine refuses runtime calls from other origins. Neither release waits for this.

## 2026-12-06
**It did, on a Mac.** Tried on macOS 27.0.1 with the served build on scratch data: a session whose agent wrote `[the away page](http://127.0.0.1:34613/away)`, loaded in a WebKit view set up as Wails 3.0.0's window is (a navigation delegate with no policy method and a UI delegate that makes no web view, as `webview_window_darwin.m` has), driven with real AppKit events and a drop handed to the view as AppKit hands one; a local server logged what was fetched and the engine's open-in-browser calls were caught, not sent.

| On the link | Before | Now |
|---|---|---|
| Click, Cmd-, Shift-, Option-click, Enter on it | the link's `onClick` opens it in the browser | the same |
| Middle click (Cmd-middle too) | **the app's view loaded the link**: `auxclick` fires, not `click`, so `onClick` never ran | opens it in the browser; the view stays |
| Context menu (Ctrl-click, or a right click with the link's text selected, where Wails shows the system's menu): Open Link | **the view loaded the link** | refused by the window's policy: nothing happens |
| Context menu: Open Link in New Window | WebKit asked for a new web view, Wails makes none: nothing | the same |
| Dropped on the conversation from another app | **the view loaded the link** | refused: nothing happens |
| Dropped on the message box | the address goes into the box as text | the same |

A view that loaded the link shows that page with no way back but quitting the app; the page cannot call the engine (another origin), but can send Wails' window messages (drag, resize). An agent's link dragged and dropped back on the same page does not load in WebKit or Chromium (`m_didInitiateDrag`, by reading), but dropped on a session's own window it would, as from another app. On the real desktop app (Wails' own window and delegate, in a throwaway bundle on scratch data, with a throwaway probe in the page that activated a link to a local server and then reloaded; no input could be sent to another process here, so no real middle click): without the window's policy the page was replaced by the link's; with it the link was not even fetched, a frame in the page still loaded, the page was still the app's afterwards and a reload still worked.

**Linux, WebKitGTK, by reading, not tried** (no Linux desktop or Docker here): the same WebCore, so a middle click fires `auxclick` and loads the link; Wails 3.0.0 connects no `decide-policy` and passes drags that carry no files to WebKit, which loads a dropped link. The page's guard below holds there too, and each web view now stops a load of anything but the app's page in the view's main frame when it starts (`load-changed` speaks of the main frame only; WebKitGTK's navigation policy does not say which frame a load is for, and the Preview tab's frame must go where it likes) and shows no error page for it. Unlike the Mac's, this stops the load once its request has gone out. The C was checked against stub headers only; CI's Linux test job builds without the gtk3 tag, so `make linux-build` or CI's `package-linux` (on a tag or by hand) is the first to compile it.

**Windows, WebView2, by reading, not tried:** Wails 3.0.0 handles neither `NavigationStarting` (its handler only resets regions) nor `NewWindowRequested`, and hands the CoreWebView2 to no one. A middle click fires `auxclick` in Chromium, whose default opens a new window, and WebView2 opens one no one handles "on a popup window" of the app's (Microsoft's documentation); a dropped link loads in the view, which is why Wails' own runtime cancels file drops. Both are stopped now by the page's guard, as on the other systems (`preventDefault` in `auxclick` cancels it in Chromium, per MDN). "Open link in new window" from WebView2's context menu on a selected link still opens such a popup; the app's window stays the app's. Left as OQ-065.

**The fix.** `frontend/src/links.ts`, installed on the document in `main.tsx`: a middle click on any link (`a[href]`, not only the agent's) opens it in the browser as a click does, if `safeHref` takes it, and nothing else; a drop no part of the page took is refused, except into a text field and except files. On a Mac, `darwin.PrepareWebViews` gives Wails' `WebviewWindowDelegate` class a `webView:decidePolicyForNavigationAction:decisionHandler:` before the first window opens (WebKit asks a delegate what it implements once): a frame goes where it likes, the page itself and a new window only to `wails://localhost` (`staysInApp`), so a reload and a session's own window still load, and so do the Preview tab and a PDF. It fails, logged, if Wails has no such class or a policy of its own. On Linux the same rule in `webview_gtk3.go`, with `wails://` with no host too, since Wails' Reload loads that. `PrepareWebViews` now returns an error, and the served build skips it, having no web view.

**Tests.** `links.test.ts` (a middle click opens and prevents, other buttons and handled events are left alone, drops refused except text fields, files and handled ones); `TestStaysInApp` in `internal/platform/darwin` and `internal/platform/linux`; `TestWindowsAreKeptOnTheAppsPage` in `cmd/freeloop`, which fails when Wails' class is missing (tried by renaming it); and the app check's step "an agent's link opens outside the app, however it is activated" on a seeded session "Check link": `drive.swift` now sends a real middle click (`[x, y, -2]`) and drops a link (`drop`). Run alone on the fixed build, its three checks pass; on the build before, the view tried to load the agent's link and the run ended with "the page did not load: … the-agents-link-left-the-app". The middle click needs a real button 2: `NSEvent.mouseEvent` leaves the button at 0, which WebKit takes for the left one.
