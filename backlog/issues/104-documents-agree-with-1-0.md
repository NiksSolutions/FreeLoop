---
title: The documents agree with the release (1.0.1)
status: open
type: afk
blockedBy: []
prd: fixes-after-the-1-0-review
---

## What
The documents a reader checks say what 1.0.0 is.

## Acceptance
- `docs/RISKS.md` P-03 and `docs/SECURITY.md` say Windows was run by a person on 2026-12-01 (issue 055).
- `docs/VISION.md` says Goose is pinned and passes.
- `docs/ROADMAP.md` no longer says the in-app help omits New harness.
- The outbound connections list in `README.md`, the privacy help page (each language) and `CLAUDE.md` names the Git for Windows download and the npm registry the presets' `npx` fetches from; the count is eight.
- `README.md` mentions the AppArmor step for Ubuntu 24.04 and points to the troubleshooting help.
- OQ-061 is closed with what 1.0.0 does, or stated as a known gap for the 1.0.1 notes.
- `docs/CHECKLIST-0.1.md` keeps its name; its title says it is the record for 1.0.0.
- `README.md`'s two absolute sentences about the broker become: nothing Freeloop runs for an agent happens without the user's policy; what an external agent does in its own process is held by the sandbox, not the broker.
- `CONTRIBUTING.md` says code contributions are not open yet and no date is set; issues and security reports are welcome.
- `docs/RISKS.md` records as known: the two-rename window of the Mac and Windows update swap; a restored database copy bringing back deleted sessions and trust; an at-rest session's last turns missing from usage after a power loss; the release job's shared artifact namespace.

## Notes
- The release notes' sentence on other users stays as it is.
- Check each claim against the code before writing it.
