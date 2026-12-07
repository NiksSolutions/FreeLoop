---
title: Release 1.0.1
status: done
type: human
blockedBy: [101-deny-rules-hold-in-the-sandbox, 102-compaction-always-ends, 103-linux-update-replaces-only-its-own-appimage, 104-documents-agree-with-1-0, 105-every-permission-request-has-a-card, 106-budgets-hold-when-spend-cannot-be-read, 107-approval-keys-need-a-visible-card]
prd: fixes-after-the-1-0-review
---

## What
1.0.1 is published as the latest release, signed with the second key only.

## Acceptance
- `make lint`, `make test` and `make check-app` pass on the commit.
- The version is 1.0.1 everywhere 1.0.0 was, and `docs/release-notes/1.0.1.md` says what changed, that a beta cannot update in place and takes the download, and that a sandboxed command can no longer rename a folder holding a protected path.
- A dry run of the commit passes.
- One real copy of 1.0.0 is updated to 1.0.1 through the app on the owner's Mac before it is published as latest.
- The tag's run passes with the owner's approval of the `release` environment; the signature verifies with the second key.

## Notes
- Needs the owner: the approval, and the update on their Mac.

## 2026-12-06
- The version and the notes are in. Two gates of the PRD are not met as written, by the owner's word to release once everything is green: the sandbox fix has not run in a real bubblewrap (CI's Linux job runs `TestAProtectedFileIsFound`, not the sandbox tests), and a request with no tool call from a real external agent has not been answered live (the fold's tests and a recorded session cover it). Both are in the notes' known gaps.
- The app check on the owner's Mac failed one step in five of eight runs that day, the phone app's "the keyboard opening keeps it in view", on the code before issue 107 as well as after; it passed in the others. CI's macOS job decides.
- Published as the latest release on 2026-12-06 at 15:44 UTC, by the owner's word, before the real update from 1.0.0: the tag's run passed with the owner's approval, the list of 25 files verifies with the second key and not the first, `BUILDINFO.txt` names 6b4783c, and the release has the same files as 1.0.0. Left open: updating a real copy of 1.0.0 through the app, now that the release is the latest.

## 2026-12-07
- Done. The owner reports that their Mac's copy of 1.0.0 updated itself to 1.0.1 through the app, after the release was published as the latest; their running app had been started with `--after-update`.
