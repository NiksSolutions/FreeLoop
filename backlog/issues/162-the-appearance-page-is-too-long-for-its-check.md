---
title: "Settings → Appearance is longer than make check-app allows on macOS 26"
status: open
type: afk
blockedBy: []
---

## What
Found on 2026-12-23 while checking the fixes of the review, at 5d890ad and on the branch alike.

`make check-app` fails one check on a Mac with macOS 26.7: `Appearance is not a long page: 2644 px` (`scripts/appcheck/scenario.js`, "the app's settings are seven short pages", which allows less than 2600 px; GUI-056, SET-007). CI's Mac job runs macOS 15 and passed it for 1.1.0, so nobody is told.

Likely, not proven: the page passed on 2026-12-15 on the same Mac, and glass and the window's opacity (GUI-056, 810a046) were added to it the day after; macOS 26 may draw the page's controls taller than macOS 15 does. Measure the page's height on both before choosing.

## Acceptance
- `make check-app` passes on macOS 26 and on CI's macOS 15.
- The page is shorter, by moving or folding a section; the limit is raised only if the page is found to read well as it is, with the reason beside the number.
- If the page changes, `make help-shots` is run for the help pages that show it.
