---
title: Release 1.0.2
status: done
type: human
blockedBy: [108-release-1-0-1, 109-an-overflow-compacts-and-retries, 110-a-deleted-sessions-spend-stays, 111-the-board-prices-a-run-without-rereading, 112-ollama-requests-time-out, 113-a-read-is-judged-on-the-path-opened, 114-a-failed-git-status-keeps-the-last-state, 115-an-unreadable-settings-file-counts-as-hooks, 116-the-registry-fetch-stays-public, 117-a-session-moves-only-at-a-turns-boundaries, 118-search-drafts-and-status-in-the-window]
prd: fixes-after-the-1-0-review
---

## What
1.0.2 is published as the latest release.

## Acceptance
- `make lint`, `make test` and `make check-app` pass on the commit.
- The version is 1.0.2 and `docs/release-notes/1.0.2.md` says what changed, and that usage of sessions deleted before this release stays unattributed.
- A dry run passes; the tag's run passes with the owner's approval.

## Notes
- Started only on the owner's word.

## 2026-12-07
- Started on the owner's word. The version is 1.0.2 where 1.0.1 set it, and `docs/release-notes/1.0.2.md` says what changed since 1.0.1, the features that came in beside the fixes, and that usage of sessions deleted before this release stays unattributed. The app check on the owner's Mac has hung at the terminal step since the evening of 2026-12-06, also on the code before issue 118 that passed it that afternoon, while CI's macOS app check passed on main (0ceb12d); the dry run's app check decides here.
- Before the tag, the owner found two faults, and both went into 1.0.2: a large screenshot's text was unreadable after the picture was cut to 2,000 px (6fdb1c5, SES-015), and an external agent's name for a session replaced the title the user had given it (3017864, SES-004). The dry runs of ae5beb7 and 6fdb1c5 were left behind; the one of 3017864 passed every job, its app check included.
- Published as the latest release on 2026-12-07 at 13:25 UTC, by the owner's word: the tag's run on 3017864 passed with the owner's approval of the `release` environment, the list of 25 files verifies with the second key and not the first, `BUILDINFO.txt` names 3017864, and the release has the same files as 1.0.1. `make check-app` did not pass on the owner's Mac, which has hung at the terminal step since 2026-12-06; CI's macOS app check stood in for it.
