---
title: "Verify first: the token optimizer's read-only shortcut"
status: done
type: afk
blockedBy: []
prd: fixes-after-the-1-0-review
---

## What
Find out whether, with a token optimizer on, an external agent's rewritten command is judged read-only against the wrong folder, with an attached option value (`grep -f.env`) skipped, or for `git show HEAD:.env`, and tighten the shortcut where it is.

## Acceptance
- Each of the three cases is shown end to end to ask or not to ask, and recorded here.
- Any that wrongly does not ask now asks, with a test.

## Notes
- `internal/permission/readonly.go`. SEC-017. Neither release waits for this.

## 2026-12-06
- Done. All three were real: each let a read of a protected or secret file through with no question, in ask and plan mode, for a Claude Code session with an optimizer on and no deny rule on a path. Shown end to end by `TestRewrittenReadsThatAsk` (`internal/harness/acp/approval_test.go`: the agent's request for the rewrite, through `RequestPermission`, `Policy.ReadOnlyCommand` and the broker), and case by case in `internal/permission/readonly_test.go`. The commands named below as allowed were let through before the change and now ask; the tests fail without it.
- **The wrong folder.** Claude Code's shell keeps a `cd`, and its hook input's `cwd` is that folder, but the hook passed only the command, and the broker judged the command's paths from the project's folder. After `cd sub`, `cat key` with `sub/key` a link into `~/.ssh` was allowed, as was `cat creds` in a folder named `.aws`. The hook (`freeloop optimizer-hook`) now sends the `cwd` with the command (`sessions.rewriteForAgent`), the engine keeps it with the rewrite, and `Policy.ReadOnlyCommand(root, dir, line)` judges from it: a folder not said, not absolute, outside the project or itself secret is not read-only, so it asks. The folder is given out once (`CommandOptimizer.Folder`), so the same rewrite asked about again with no hook in between, as one the model writes out itself to run from elsewhere, is judged from no folder and asks. Tests: `TestReadOnlyCommandJudgesFromTheAgentsFolder`, `TestRewriteForAgent`, `TestOptimizerHook`. A folder spelled otherwise than the project (`/var` and `/private/var`) is resolved first, so that a file that does not exist yet stays inside.
- **An attached value.** A word starting with `-` and holding no `=` was skipped, so `grep -f.env pattern`, `grep -rf.env x`, `rg -f.env x` and `cat -- -k` (a link named like an option) were allowed. Each word is now taken as a path whole, and with each tail of a short option after its first letter, as the value may start after any of them (`namedPaths`). Asking before and after: `rg --file=.env x`, `grep --file .env x`, `cat -- .env`, and `sed -f.env` and `awk -f.env`, which are not on the list. Test: `TestReadOnlyCommandSeesAttachedValues`.
- **Git.** `HEAD:.env` was judged as a file named that, whose part after the colon the policy reads as a Windows stream and drops, so `git show HEAD:.env`, `:.env`, `main:.env`, `@:.env`, `HEAD:server.pem` and `HEAD:.aws/creds` were allowed. What follows an `=`, a colon or a comma is now judged as a path too. Asking before and after: `git show HEAD:./.env`, `git log -p -- .env`, `git diff HEAD -- .env`, and `git cat-file -p HEAD:.env` (`cat-file` is not on the list). `git show HEAD:main.go` still does not ask. Test: `TestReadOnlyCommandSeesGitsPaths`.
- **Deny rules** held already, and still do: while any deny rule names a path, every rewritten command asks, and a shell deny rule refuses what it names (`TestRewrittenReadsThatAsk`).
- **The built-in agent** does not use the shortcut: the broker judges its shell command as the model wrote it before any rewrite, and it runs in the project's folder. Asking the program from `/` changes only the rewrite, which must be the same command. None of the three cases applies to it.
- Left as they are: a read that names no secret still reaches one, as `grep -rn TOKEN .`, `git log -p` and `git diff` do when `.env` is present or tracked; the agent runs these unasked without an optimizer too. Git reads `HEAD:<path>` from the repository's top, so in a project below it the path is judged by its name only. The folder is the one the hook saw just before the run, and a `cd` the agent ran at the same moment could still change it. A rewritten read in an added folder outside the project now asks.
