---
title: Verify first: an agent-written link activated without a click
status: open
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
