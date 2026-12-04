# Developing Freeloop

How the code fits together and how to extend it (NFR-REL-004). [ARCHITECTURE.md](ARCHITECTURE.md) has the full design and the "As built" notes per feature; [REQUIREMENTS.md](REQUIREMENTS.md) the requirement IDs this guide refers to.

## The shape of it in one page

```
React UI (frontend/src)  ──Wails bindings──▶  EngineService (cmd/freeloop, thin adapter)
                                                     │
                                                     ▼
                                     internal/engine  (the only public surface)
                ┌───────────────┬───────────────┬──┴─────────────┬───────────────────┐
                ▼               ▼               ▼                ▼                   ▼
        harness/builtin   harness/acp     permission       environment          store
        (the loop, tools) (ACP client)    (broker, rules,  (files, processes:   (SQLite index,
                │               │          protected paths, Local, Docker, SSH)  JSONL transcripts,
                ▼               │          hooks)                                search index)
        provider/*  ◀───────────┘
        (anthropic, openaicompat, openairesponses, gemini, ollama, scripted)
```

- A **session** is driven by a harness. Both harnesses emit the same versioned events (`internal/event`, `schemas/events.json`), send every side effect through the permission broker, and reach files and processes only through an `Environment`.
- The **store** writes each event to the session's JSONL file before anything else sees it; the UI folds events into the view (`frontend/src/transcript.ts`), so a reload and live streaming are the same code.
- **Config** is YAML in the data folder (`internal/config`), reloaded when it changes (`internal/engine/watch.go`); secrets are only in the system's keyring (the macOS Keychain, the Windows Credential Manager, the Linux Secret Service), together in one item (`secrets.Vault`, over the backend in `internal/platform/darwin`, `windows` or `linux`). The window changes `config.yaml` only through `settingsSaver.change(patch)` (`frontend/src/settingsSaver.ts`, `configSave.ts`): a JSON merge patch of what changed, sent one at a time and merged by `Engine.ChangeSettings` into what the engine has, never a whole config, which would carry another writer's older values (issue 091); the Wails service does not bind `SaveSettings` for that reason. In the engine, a change to the config goes through `updateSettings`, which holds `settingsMu` from the read to the write; `providersMu` and `mcpListMu` do the same for `providers.yaml` and `mcp.yaml`, and a new file that is a list read, changed and written whole needs a lock of its own like them.

Rules the lint enforces (`internal/archtest`): no `os/exec` or file I/O in the engine outside `internal/environment` (and the store, config and platform packages); Wails only in `cmd/freeloop`; macOS-only code only in `internal/platform/darwin`. The other hard rules are in [CLAUDE.md](../CLAUDE.md).

## Build and test

- `make tools` once, then `make dev` (live reload; `FREELOOP_DEV=1` adds a scripted demo provider, `FREELOOP_HOME=/some/dir` keeps your data apart).
- The development switches (`FREELOOP_DEV`, `FREELOOP_DEV_*`, `FREELOOP_RELEASE_API`, `FREELOOP_HOME`) work in every build but the one users get: `make dmg` and `make release` (and `make package SHIPPED=1`) link it with `-X main.shipped=1`, and that build ignores them and logs their names once at start. `make build`, `make package`, `make dev` and the served build keep them. Read a new switch with `devEnv` in `cmd/freeloop/devenv.go`; the architecture test fails on any other read of a `FREELOOP_` variable there, and on one elsewhere outside `internal/store`'s test-only event check.
- Voice input (GUI-050) runs whisper.cpp's `whisper-cli`. A Mac app carries it: `make package` runs `make whisper-cli` (`scripts/whisper-cli.sh`), which builds it from the pinned source tarball into `bin/whisper-cli` and needs cmake: if it is missing and Homebrew is there, the script asks to run `brew install cmake` (in a terminal; `FREELOOP_INSTALL_CMAKE=1` says yes without asking, `0` no) and `make install` asks before it quits or moves the old app (`scripts/whisper-cli.sh --need`); a build from `make dev` finds the program there too. On Windows and Linux the app downloads whisper.cpp's own release when the user asks. To move to a newer whisper.cpp, change the version and tarball checksum in the script and the release assets, their sizes and GitHub's digests in `config.BuiltinSpeech`; the model is pinned to a Hugging Face revision there too. `FREELOOP_DEV_VOICE=scripted` (set by `make check-app`) fakes the download, records a tone and answers with a fixed text, as the check has no microphone.
- **Moving the pinned Node.js (HRN-022).** The Node.js the app downloads for agents is `config.BuiltinNode` (`internal/config/node.go`): one version, and for each system the archive's address, size, SHA-256 and top folder. Move it with each security release of the active LTS: take the version from `https://nodejs.org/dist/index.json`; fetch that release's `SHASUMS256.txt` and `SHASUMS256.txt.sig`, and the release team's active keys (`gpg-only-active-keys/pubring.kbx` in github.com/nodejs/release-keys); in a throwaway `GNUPGHOME`, `gpg --no-default-keyring --keyring ./pubring.kbx --verify SHASUMS256.txt.sig SHASUMS256.txt` must say *Good signature*; then copy the lines for `darwin-arm64.tar.gz`, `linux-x64.tar.gz`, `linux-arm64.tar.gz`, `win-x64.zip` and `win-arm64.zip`, with each file's size (`curl -sI`). It unpacks to `node-<version>` in the app's caches, so a new pin downloads afresh on the next click. A preset's `node` is the oldest major its package's `engines` field allows, and its `signIn` is pinned like its own package.
- **Moving the pinned Git for Windows (OQ-043).** The installer the app runs on a Windows without Git Bash is `config.BuiltinGitForWindows` (`internal/config/gitwindows.go`): one version, and for `windows/amd64` and `windows/arm64` the address, size and SHA-256 of `Git-<version>-64-bit.exe` and `Git-<version>-arm64.exe`. Move it with Git for Windows' releases: `gh api repos/git-for-windows/git/releases/latest` gives each asset's size and the SHA-256 GitHub records (`digest`), which must match the table in the release's notes. The engine runs it with `/VERYSILENT ... /DIR=%LocalAppData%\Programs\Git` (`gitInstallerArgv`): silent, the installer would keep Program Files, which a user without administrator rights cannot write to. It is the user's Git from then on; the pin only matters for a Windows that has none.
- What a commit costs (GUI-051) is folded from the transcripts like the activity table: `Store.FoldWork` folds a session again whole when it moved on, within a time budget, into `work_commits` (one row per SHA), `work_usage` (each turn's use) and `usage_buckets` (five-minute use, kept for good). They are made with `IF NOT EXISTS` outside the migrations, as `limit_reports` is, so an older build still opens the database; `sessions.work_seq` is an added column. `git_state` events list the commits HEAD moved forward over; for transcripts from before that, the fold asks the engine's resolver once per move and keeps the answer in `work_resolved`. The engine joins the rows and prices them at query time.
- The phone server (GUI-052) is `internal/remote`, an adapter over the engine like `internal/rpc`, started by `cmd/freeloop/phone.go`, which also holds keep-awake. It serves only its listed routes; anything new the phone may do goes through an engine method made for it (`PromptFrom`, `DecideOnce`), never through the bindings. What lets a session act from the phone (an answer, a message) is served through `checked`, which needs a passkey check less than 18 hours old (`passkey.go`, OQ-052); reading and stopping are served through `authed`. The phone app is a second Vite build (`vite.phone.config.ts`, root `frontend/phone`) into `dist/phone`; it imports no Wails runtime, so shared components reach links and the clipboard through `src/host.ts`. Its Content Security Policy is a header from the server. `make check-app` gives it a port of its own.
- `make test` runs the Go tests, `cmd/` included, with the race detector and the frontend tests (`node --test`, no framework). One test: `go test ./internal/<pkg>/ -run '^TestName$'`.
- Fuzz targets guard what the policy rests on: `FuzzDenyRuleHoldsThroughWrappers` wraps commands a deny rule stops in what a shell sees through (launchers, lists, groups, subshells, substitutions, `sh -c`, `eval`, line continuations) and requires bypass mode never to allow them; `FuzzRulesNeverPanic`, `FuzzProtectedPathsHoldInAnyCase` (macOS and Windows) and the store's `FuzzParseEvents` cover the rest. Run one with `go test ./internal/permission/ -run '^$' -fuzz '^FuzzDenyRuleHoldsThroughWrappers$' -fuzztime 2m`; an input that fails is written to the package's `testdata/fuzz` and runs with `make test` from then on, so commit it with the fix. CI's `fuzz` job runs each for three minutes weekly and from the Actions page. The first runs, on 2026-11-20, found four ways past a deny rule: a line continuation, a subshell after a keyword, shells nested four deep, and quotes closed and reopened inside a nested shell.
- `make lint` runs gofmt, `go vet`, the architecture test, `tsc` and ESLint's two hooks rules (`rules-of-hooks`, `exhaustive-deps`, nothing else; `frontend/lint/`, apart from the app's packages because typescript-eslint cannot load TypeScript 7 yet). Both pass before every commit. An effect that must not rerun when a callback or a value it reads changes takes it through `useEffectEvent` (`const loadNow = useEffectEvent(load)`, called from the effect); an exemption is a `eslint-disable-next-line` with its reason after `--`.
- Ask the user with `ask` (`frontend/src/ask.ts`), never the page's `confirm`, `alert` or `prompt`: Wails gives the web view no way to show them, so the packaged app answers no without showing anything, while a browser shows them. A test holds this. A served build has no native dialogs and its `ask` never answers, so a check there answers that call itself.
- The app's icon is `build/appicon.png`, drawn by `scripts/make-icon.swift`; `scripts/make-icon.sh` runs that and makes `build/darwin/icons.icns`, `build/windows/icon.ico` (through the pinned `wails3`) the PNGs in `build/linux/icons`, and the Windows installer's Welcome and Finish picture `build/windows/welcome.bmp` (`build/windows/welcome.py`, standard-library Python) (`ICONS_ONLY=1` skips the drawing). There is no `Assets.car`: it needs full Xcode to make, and it would win over the `.icns`.
- **Windows and Linux builds (NFR-XPLAT-003).** `Taskfile.yml`'s `build`, `package` and `run` pick the host's platform from `build/darwin`, `build/windows` or `build/linux`. Pass the architecture to these tasks as an environment variable (`ARCH=arm64 wails3 task windows:package`), because Task does not pass command-line variables to an included file's vars.
  - `make windows-exe` cross-compiles `bin/windows-{amd64,arm64}/Freeloop.exe` from any host (pure Go, `CGO_ENABLED=0`, `-H windowsgui`, `-X main.shipped=1`). Its resource comes from `wails3 generate syso`, written next to `main` for the one build and then removed: the icon, the version, and `build/windows/freeloop.exe.manifest` (Windows 10 and later, per-monitor v2 DPI awareness, long paths, common controls v6).
  - `make windows` also builds, per architecture, `bin/Freeloop-<version>-windows-<arch>-setup.exe` (`build/windows/installer.nsi`) and `-portable.zip`. The installer installs per user under `%LOCALAPPDATA%\Programs\Freeloop`, refuses Windows older than 10 1809 (ConPTY, AF_UNIX), offers Microsoft's WebView2 bootstrapper when the runtime is missing, and registers an uninstaller that keeps the user's data. It needs NSIS 3 (`brew install makensis`, `apt install nsis`) and `zip`, and the target says so when they are missing. The installer and the exe carry no Authenticode signature (OQ-057).
  - `make linux-package` builds `bin/Freeloop-<version>-linux-<arch>.AppImage` and `.deb` in the Docker image (`build/linux/Dockerfile`, which adds the pinned `wails3`, a checksummed linuxdeploy and a checksummed AppImage runtime, `APPIMAGE_RUNTIME_VERSION` with its SHA-256 per architecture, which both AppImage steps put in front instead of downloading the newest; `build/linux/package.sh` runs inside). Each architecture builds natively in its own container. By default only the Docker machine's own architecture is built; `LINUX_ARCHS="amd64 arm64"` adds the other one, emulated through `--platform`. That works under QEMU, but under Rosetta (Colima's `vz` with `rosetta: true`, and Docker Desktop's default) the Go toolchain crashes with heap errors while building. So on Apple Silicon the amd64 packages come from CI's amd64 runner, an amd64 Linux machine, or a Docker that emulates with QEMU only. The `.deb` (nfpm inside `wails3`, `build/linux/nfpm/nfpm.yaml`) depends on `libgtk-3-0` and `libwebkit2gtk-4.1-0`, recommends `bubblewrap`, a Secret Service and `git`, and installs `/usr/bin/freeloop`, `freeloop.desktop` and hicolor icons. The AppImage bundles WebKitGTK through linuxdeploy's GTK plugin, and `bin/Freeloop-<version>-linux-<arch>-sources.tar` beside it holds the source of the Ubuntu packages it carries ("The source of what the AppImage carries", below).
- `make check-app` drives the real interface on the real engine in a real WebKit view, on scratch data: sending, approving, following the agent, panes, a setting reaching its file. It runs the served build, since a packaged app cannot be scripted, so a native dialog is the one thing it answers itself. Add a step for a bug only the running app can show, and put the bug back once to see the step fail: its first version passed with the scrolling bug in place. A second pass (`scripts/appcheck/lived-in.js`, data from `lived-in.sh`) runs the same app on a data folder set up as a user's is after weeks: a default profile on an external agent, a global rule allowing shell, 40 skills with long descriptions, a default token optimizer, a hook written by hand, an MCP server that cannot start, 30 sessions. A bug that shows only on settings a fresh folder lacks goes there; the demo running on the default profile's agent was one. Both scenarios share the helpers in `lib.js`.
- A UI change is checked in the running app: build the frontend, `go build -tags server ./cmd/freeloop`, run it with `FREELOOP_DEV=1 FREELOOP_HOME=<scratch> WAILS_SERVER_PORT=<port>` and open it in a browser. **That build serves the whole engine on a local port, with no sign-in:** any process on this machine, other users' and sandboxed commands included, can call it, and through a terminal run commands as you. Use it on scratch data, stop it when done, and never ship it. Keyring entries are shared across data folders, so give a test provider a name of its own: one with a real provider's name overwrites its key, or set `FREELOOP_DEV_SECRETS=memory` to leave the keyring out (any build but a shipped one reads it: the packaged app on scratch data too, as memcheck runs it); with that, a scratch folder's approvals last only until the app stops. That build has no dialogs: `FREELOOP_DEV_BACKUP=<file>` is the backup a restore previews.
- Docker tests need a running daemon (Colima or Docker Desktop) and skip without one.
- `make memcheck` packages the app, starts it on a scratch data folder, runs a demo turn in ten sessions through the command line and checks the idle footprint of the app and its WebKit processes against the 300 MB of NFR-PERF-004 (`scripts/memcheck.sh`; the window opens while it runs). A process `footprint` cannot measure, or finding no WebKit process started with the app, fails the check rather than counting as 0 MB. `TestIdleSessionsMemory` guards the engine's share in `make test`. It then runs `TestMemcheckIdleStop`, ten sessions on the reference agent: ten agent processes alive after their turns, none after the idle time (OQ-053; the shortest a setting allows, a minute; `NO_IDLE_CHECK=1` skips it).

## The command line

While the app runs, the same binary is a command line for it (EXT-004): `Freeloop.app/Contents/MacOS/Freeloop help` lists the commands (link it as `freeloop` on your PATH). `freeloop new ~/code/app -provider work -model claude-x` starts a session and prints its ID, `freeloop prompt <id> "fix the failing test"` streams the reply, `freeloop approvals` / `freeloop approve <request>` answer what waits, and `freeloop optimizer <id> rtk` switches a session's token optimizer. `freeloop check -project . shell git push origin main` says whether a call would be allowed, asked about or denied, and by which rule (SEC-018); it exits 0, 2 or 3 for those and 1 on an error, so a script or CI can assert a rule holds. Scripts can speak the JSON-RPC directly; `internal/rpc` has the methods.

## Adding a provider

**An OpenAI-compatible endpoint** needs no new code beyond a preset: add a `Preset` to `openaicompat.Presets` (`internal/provider/openaicompat`) with its base URL, whether it needs a key, whether it is local, any fixed headers, `StreamUsage` to ask for `stream_options.include_usage` (a server refusing it with 400 or 422 is asked again without, and then not asked again), `ToolsKnown` when its models are known to call tools, and a `Note` for setup the user must do (a server flag, for example). Cover anything unusual in `openaicompat_test.go` against an `httptest` server.

**A new adapter** implements `provider.Provider` (`internal/provider/provider.go`):

- `Stream` returns a channel that ends with exactly one `EventDone` (the whole message, its stop reason and usage) or `EventError`. Text and thinking arrive as deltas before it. A provider that learns the tokens it has spent before the end sends `EventUsage` with the running totals (each replaces the one before), so a call that is stopped or fails still has them: the built-in loop records them as a usage event marked `partial` (PRV-008).
- Normalize inside the adapter: tool-call IDs (make them up with `provider.CallIDs` when the endpoint has none, so they carry a random part and do not repeat in a session's history after a restart), tool arguments buffered to complete JSON, reasoning fields. The harness only ever sees `provider` types (PRV-004).
- Report HTTP failures as `*provider.HTTPError` (`provider.NewHTTPError(resp, message)`), so the loop retries timeouts, rate limits and server errors and honours `Retry-After` (PRV-010). An error event inside a stream that began fine is reported the same way, with the status its kind stands for (an overload as 529, a rate limit as 429). Dropped connections and timeouts are retried without one. Name the cause in the message ("rejected the API key (401)"); never put a key in it.
- `Capabilities` says what the loop may rely on per model (`ModelCaps`); return `CapsUnknown` when you do not know, and the capability probe settles it.
- Use `http.DefaultTransport` (a plain `&http.Client{}` does), so local-only mode covers the adapter (NFR-OFF-003).

`anthropic`, `openairesponses` and `gemini` are the adapters on official SDKs to copy from. Then give it a `provider.Type`, build it in `Engine.provider` and accept the type in `SaveProvider` (`internal/engine/providers.go`), offer it in `ProviderPresets`, and add the form fields it needs to `Providers.tsx`. Test against an `httptest` server: streaming, tool calls, errors and model listing.

The in-app demo (GUI-045) runs on `scripted.Tour`, as the provider `freeloop-tour`: it exists in every build, unlike `demo`, which `FREELOOP_DEV=1` adds, and it is never listed or saved, so no picker offers it. Its steps are the demo's script; changing one means updating `internal/engine/demo_test.go` and the "the demo runs a tour and removes itself" step in `scripts/appcheck/scenario.js`.

## Adding a harness preset

An external agent that speaks ACP over stdio is a preset, not code (HRN-005). Save a YAML file as `presets/harnesses/<id>.yaml` in the data folder:

```yaml
name: My agent
description: What it is, shown where presets are chosen.
command: npx                      # run through the login shell, so npx and the like resolve
args: ["-y", "my-agent-acp@1.2.3"] # pin a version
env:                              # optional; never credentials for a subscription agent
  MY_AGENT_LOG: warn
modes:                            # the app's modes to the agent's session modes
  ask: default
  accept_edits: acceptEdits
  plan: plan
notes: Sign in once with `my-agent login` in a terminal.
skills: claude-plugin             # optional: an agent on the Claude Agent SDK: it takes the session's skills as a Claude Code plugin (SKL-008) and reports tokens per model call (PRV-008)
hideText: ["[DEBUG]"]             # optional: starts of agent messages meant for machines, left out of the conversation
missingFileIsEmpty: true          # optional: for an agent that cannot recognize ACP's "not found" when reading a file it will create
inputCountsCache: true            # optional: the input tokens it reports for a turn include the cached ones, as OpenAI's and Gemini's APIs count them (PRV-008)
decidesItself:                    # optional: what the agent approves by itself, for the Policy page and freeloop check (SEC-018)
  - mode: auto                    # optional: only in this mode
    text: In auto mode it approves its own tool calls, which never reach Freeloop.
```

Read the agent's real mode IDs from its `session/new` reply, not its docs, and choose the mode in which it **asks**, for `accept_edits` and `bypass` too if need be: the broker applies the session's real mode to what it asks, while a mode that approves by itself acts out of the app's sight. `plan` must be a mode that cannot write; with none, leave it out, and the app refuses to use the agent for reviews.

The built-in presets are checked by `make verify-agents`, which runs each real agent at its pinned version on a local stand-in for its model, also in a repository whose own config tells the agent to stop asking (give a preset a `repo` in the test if its agent reads such a file); add a case to `TestPresetScenarios` (`internal/harness/acp/presets_test.go`) with a new one, and rerun it when you change a version. It also checks how each agent reports its usage: per model call, a turn's total, or none, and the model it names (PRV-008). ACP leaves open whether a turn's `inputTokens` include the cached ones: read the agent's code, and set `inputCountsCache` when they do (Gemini CLI and Copilot CLI; Codex's adapter takes them out itself), or a turn that mostly read the cache is priced about ten times over. A turn's total is never priced as one long prompt, since it adds up several calls; a new version that changes that fails there, and a preset for an agent that reports no tokens leaves its sessions unpriced, said as "not reported by the agent".

A preset file starts an agent only after the user approves it in Settings, and any change ends that; one made with "New harness…" is approved already. The same holds for a hook in `config.yaml` or a profile that was not written in the app (`internal/engine/approvals.go`), and for what changes how much is asked or confined: an allow rule in `rules.yaml`, a profile or an environment, an environment's settings, `permissions.allowBypass`, a profile's `mode: accept_edits` and a file's choice of token optimizer. Nothing is sent to an address from a file until it is approved either: a provider's, `web.searchURL`, `mcp.registryURL`, a profile's `fallback`, and the update check. A test that writes one of those files after `Open` calls `approveFiles`. A new setting that can make the app ask less, confine less or send elsewhere belongs in `fileItems`, which the restore preview reads too.

The agent runs in the session's environment, its file and terminal requests go through the environment and the permission broker like everything else, and it signs in on its own: Freeloop never reads, stores or forwards a vendor's tokens (HRN-008). Presets that ship with the app are in `config.BuiltinPresets`; a file with the same ID replaces one. To test a preset, run the HRN-005 scenario from REQUIREMENTS.md against it; `internal/harness/acp/acptest` is a reference agent for the client's own tests.

## Making a release

A release comes from a tag, made by CI (the `release`, `sign` and `publish` jobs in `.github/workflows/ci.yml`).

**Once, before the next tag: a protected environment for the signing key (issue 065).** These are repository settings the workflow cannot make, so the owner makes them, in this order. Until they are made, a workflow on any branch, written by anyone who can push to the repository, can read `RELEASE_SIGNING_KEY`, and anyone who can push can push a `v*` tag.

1. **Make the environment.** Settings → Environments → *New environment*, named `release`. Under *Deployment protection rules* tick *Required reviewers* and add yourself; leave *Prevent self-review* unticked, since you push the tag and with it ticked nobody could approve; save the rules. Under *Deployment branches and tags* choose *Selected branches and tags*, then *Add deployment branch or tag rule*: ref type *Tag*, name pattern `v*`. Add no branch rule: no branch's run may reach the key.
2. **Move the key.** GitHub never shows a secret again, so the value comes from the file `make release-key` wrote (`~/.config/freeloop-release/signing.key`, or its copy in your password manager). In the environment, *Add environment secret*, named `RELEASE_SIGNING_KEY`, with that file's one line; or `gh secret set RELEASE_SIGNING_KEY --env release < ~/.config/freeloop-release/signing.key`. Then delete the repository secret: Settings → Secrets and variables → Actions → *Repository secrets*, or `gh secret delete RELEASE_SIGNING_KEY`. Until step 3 is pushed, a tag's run finds no key and fails at *Sign the checksums*, which publishes nothing; tag nothing in between.
3. **Name the environment in the `sign` job.** In `.github/workflows/ci.yml`, the comment above `sign:` that begins "FOR THE OWNER (issue 065)" marks the place. Add this line under the job's `if:` and change that paragraph of the comment to say the key lives in the `release` environment:

   ```yaml
       environment: ${{ startsWith(github.ref, 'refs/tags/v') && !inputs.dry_run && 'release' || '' }}
   ```

   Not a plain `environment: release`, as the comment has it: `sign` runs in a dry run too (it checks the checksums and says NOT SIGNED), and a dry run from `main` would then be refused by the `v*` tag rule and fail. With the expression a tag's run names `release` and a dry run names none and gets no key, as now. GitHub's documentation allows an expression there but does not say what an empty name does, so the next dry run checks it (step 4 below): its `sign` job must run without waiting for a review. If it fails or waits instead, make `sign`'s `if:` a tag's run alone (`startsWith(github.ref, 'refs/tags/v') && !inputs.dry_run`), remove its *A dry run is not signed* step and write a plain `environment: release`. Push and let CI pass.
4. **Optional: who may push a release tag.** Settings → Rules → Rulesets → *New ruleset* → *New tag ruleset*: a name such as `release tags`, enforcement *Active*, *Repository admin* in the bypass list, *Add target* → *Include by pattern* `v*`, and the rules *Restrict creations*, *Restrict updates* and *Restrict deletions*. Then only you can push, move or delete a `v*` tag. The environment's reviewer already keeps anyone else's tag from being signed; this keeps such a tag from existing.

When these are done, say so under "Signing a release" below, where the key's place is described.

**Every release**, in this order:

1. **Set the version** in `internal/engine/updates.go` (`AppVersion`), `build/config.yml`, `frontend/package.json` and its lockfile (both of its `"version"` lines; `npm install --package-lock-only` with an older npm than the one that wrote the lockfile changes other lines too), and the two `Info.plist` files, which take only numbers: `0.1.0` for `0.1.0-beta.1`. `TestAppVersionMatchesTheBuild` fails on any you miss. The Windows and Linux packages take the version from `build/config.yml`.
2. **Write `docs/release-notes/<version>.md`**: what it is, how to open an unsigned download, what is missing. The release job refuses a tag, or a dry run, without one.
3. **Push and wait for CI to pass** (`gh run watch`).
4. **Dry run.** Actions → CI → *Run workflow*, on `main`, with *Build the release files without making a release* ticked; or `gh workflow run CI --ref main -f dry_run=true`. It runs every check a tag would, the real agents and the reproducibility check included; then `release` builds every file of a release and keeps them, unsigned, as the artifact `release-<version>` for seven days, and `sign` checks their checksums and says NOT SIGNED, since the key reaches only a tag's run. Note the commit it ran on: `gh run list --workflow CI --event workflow_dispatch --limit 1 --json databaseId,headSha,conclusion`.
5. **Read the artifact.** `gh run download <run id> -n release-<version> -D <empty folder>`, then in that folder `shasum -a 256 -c SHA256SUMS`. It should hold what "What it builds" below lists for all three platforms; open the app from the DMG and read its version in Settings → Data → *This build*.
6. **Tag that commit and push the tag**: `git tag v<version> <commit> && git push origin v<version>`. The tag must be `v` plus `AppVersion`; the release job refuses another. CI finds the dry run of step 4 (the job `proven`: a dry run of the same commit whose `release` job passed, which waits for every check) and takes the checks from it: the tests, the build and lint, the app check and the real agents are not run a second time on the same code. The reproducibility check runs again, and `release` builds the files anew; without such a dry run, or if finding it fails, every check runs again first. Then `release` builds the files, `sign` waits for you once the environment exists (on the run's page, *Review deployments*, tick `release`, *Approve and deploy*) and signs their checksums, and `publish` makes a **draft** pre-release with exactly the files the signature covers, the notes, and GitHub's generated list of changes after them. If the run fails, delete the tag (`git push origin :refs/tags/v<version>`, `git tag -d v<version>`), fix, and start again from step 3; only a run that passed makes a draft.
7. **Read the draft** on the Releases page: the notes, the files (the artifact's plus `SHA256SUMS.sig`); download one with `SHA256SUMS` and `SHA256SUMS.sig` and check it as README.md's "Download a release" says. Then publish it. The job makes it a pre-release; the update check, and so updating in place, only ever offers a release that is not one, so untick that for a version without `-beta`.

**When CI cannot run** (GitHub's runners are down, or the account blocks them, as it did while the repository was private), the same files come from a Mac: check out the tag, run `make test lint check-app`, then `make release` (with makensis installed and Docker running, so that the Windows and Linux files are built too), and make the draft yourself with `gh release create v<version> --draft --prerelease --verify-tag --title "Freeloop <version>" --notes-file docs/release-notes/<version>.md bin/release/*`. CI's reproducibility check (`make verify-repro REF=v<version>`) is then yours to run too.

**CI's jobs.** `dco`, on pull requests only, refuses one with a commit not signed off by its author (CONTRIBUTING.md, OQ-017). `test`, on Linux, runs on every pull request and every push that changes more than documents (`docs/` and Markdown files at the top): dependency checksums, `gofmt` and `go vet`, the Go tests with every event checked against the schema, and the frontend tests. Tests that need macOS carry a `darwin` build tag. `windows`, on `windows-latest` under Git Bash, runs on the same pushes and pull requests: `go vet`, the Go tests (with `-race` through the runner's MinGW gcc), the frontend tests, and the shipped build for both Windows architectures. On tags and from the Actions page, `package-windows` (Ubuntu with NSIS) and `package-linux` (an amd64 and an arm64 Ubuntu runner, each in the Docker image) build those platforms' release files, and the `release` job adds them to the Mac's before writing `SHA256SUMS`. `fuzz`, on Linux, weekly and from the Actions page, runs the fuzz targets for three minutes each. `vulns`, on the same schedule, runs `govulncheck` (pinned, installed in the job only) over the code that is called, for Windows whole and for Linux and macOS but for the window's shell, and `npm audit` at high severity over the frontend's packages and the lint tools; a known vulnerability in the Go standard library is fixed by moving `toolchain` in `go.mod` and `GO_VERSION` with its checksums in `build/linux/Dockerfile`. On macOS, three jobs on three runners at once, on tags and from the Actions page (`gh workflow run CI`): `build` runs the dependency checksums, `make test`, the build and lint; `appcheck` runs `make check-app` and keeps what a failed check saw as the artifact `appcheck`; `repro`, on tags and in a dry run, runs the reproducibility check, whose two clean builds need a runner's disk to themselves (with the build and the app check before them on one runner, the second build's disk image failed on the v0.1.0-beta.3 tag twice). A failure in one is run again on its own (*Re-run failed jobs*). `agents`, on macOS, runs the real agents (`make verify-agents`) weekly, on tags and in a dry run, in a job of its own: they are programs from elsewhere, so the job neither restores nor saves a cache and its checkout keeps no token. `release` waits for both package jobs and `repro`, and for `test`, `windows`, `build`, `appcheck` and `agents`, which on a tag are skipped when `proven` found a dry run of the same commit that passed them. It, the package jobs and `sign` restore no cache (setup-go's and setup-node's are off), so nothing another job wrote can reach a release file, and those that build run `make verify-deps` first. `sign`, on Ubuntu, only checks out, takes the release job's files, builds `cmd/freeloop-sign` and signs; `RELEASE_SIGNING_KEY` is passed to that one step, and only for a `v*` tag's run that is not a dry run. `publish`, the one job that may write to the repository, checks that the folder holds exactly the files `SHA256SUMS` lists, the list and its signature, and makes the draft; it builds and installs nothing. The split was made while the repository was private, when a macOS minute counted ten; since it went public (2026-11-13) every minute is free, but the app check still runs locally after an interface change rather than on every push.

What it builds:

`make release` writes `bin/release` for `RELEASE_PLATFORMS`. By default that is whatever the host can build: `mac` on a Mac, `windows` where makensis is installed, `linux` where Docker runs (for the Docker machine's architecture, see above). Name platforms to build exactly those and fail on any that cannot be built; `RELEASE_PLATFORMS=mac` gives the Mac-only release of before. What each platform adds:

- **Mac:** the DMG, its bill of materials (`Freeloop.sbom.cdx.json`, CycloneDX 1.6), the tools it was built with (`BUILDINFO.txt`), `THIRD_PARTY_NOTICES.txt`, and `APP-FILES.sha256` for every file in the bundle.
- **Windows:** the two installers and two zips, `Freeloop-windows-<arch>.sbom.cdx.json`, `THIRD_PARTY_NOTICES-windows.txt`, `BUILDINFO-windows.txt`, and `WINDOWS-FILES.sha256` for the two exes.
- **Linux:** the AppImages, each with `Freeloop-<version>-linux-<arch>-sources.tar`, the source of the Ubuntu packages it carries, the `.deb`s, `Freeloop-linux-<arch>.sbom.cdx.json`, `THIRD_PARTY_NOTICES-linux.txt`, and `BUILDINFO-linux-<arch>.txt`, which records the image's Ubuntu, glibc, GTK, WebKitGTK and linuxdeploy.

`SHA256SUMS` covers every file (`make release-sums` rewrites it after files are added by hand, and removes the signature, which `make release-sign` makes again).

### Signing a release (SEC-021)

Two signatures, for two questions (OQ-056).

**The project's own, on every system.** `make release` ends with `make release-sign`, which writes `SHA256SUMS.sig`: an Ed25519 signature over the version and `SHA256SUMS`. A copy of the app checks it before it updates itself in place (SET-008), against the public keys in `internal/release/release.go` (`Keys`). Anyone can check a downloaded release folder with `go run ./cmd/freeloop-sign verify -version <version> -dir <folder>`; `-ignore-missing` checks the signature over the whole list and only the listed files the folder holds, naming each, as a tester has only the file for their system (README.md, "Download a release").

- The key is read from `RELEASE_SIGNING_KEY` (the key itself; CI's `sign` job takes it from the secret of that name, for a `v*` tag only: a repository secret until it moves into the `release` environment) or from the file `RELEASE_SIGNING_KEY_FILE` names, by default `~/.config/freeloop-release/signing.key`. It is never in the repository.
- Without a key, `make release-sign` says NOT SIGNED and goes on, for a local build nobody updates to; `REQUIRE_SIGNATURE=1` fails instead. CI's `sign` job runs `freeloop-sign sign` and `verify` itself, fails a tag's run that has no key, and signs no dry run.
- **Not set up yet (issue 065): a protected environment for the key.** That is a repository setting the workflow cannot make, and naming an environment that does not exist would create one with no protection. The owner's steps, in order, are under "Making a release" ("Once, before the next tag"): the `release` environment with a required reviewer and `v*` tags only, `RELEASE_SIGNING_KEY` moved into it and the repository secret deleted, the environment named in the `sign` job, and a tag ruleset. Until then a workflow on any branch, written by anyone who can push to the repository, can read the secret; and anyone who can push can push a `v*` tag.
- `make release-key` makes a key once, never over an existing file, and prints its public half for `Keys`. The project's was made on 2026-11-12. Keep the file in a password manager too: it is the only copy, and without it copies that carry only its public half cannot install the next release in place.
- To replace the key: add the new public key to `Keys`, release once signed with the old key, then sign with the new one and remove the old key a release later. `freeloop-sign sign` refuses a key that is not in `Keys`.

**Apple's, for the Mac.** Without it the app is signed ad hoc, macOS asks before opening a download and the Keychain asks again after each update. With a Developer ID (OQ-057; none exists yet, so none of this has run):

1. Join the Apple Developer Program and make a "Developer ID Application" certificate in Xcode or on developer.apple.com; it lands in the login keychain. `security find-identity -v -p codesigning` shows its name.
2. Store notary credentials once: `xcrun notarytool store-credentials freeloop-notary --apple-id <id> --team-id <team> --password <app-specific password>`.
3. Build: `make release SIGN_IDENTITY="Developer ID Application: Name (TEAMID)" NOTARY_PROFILE=freeloop-notary`. The app and its speech program are signed with the hardened runtime and Apple's timestamp, the disk image is signed, sent to Apple and stapled, and only then are the checksums written.
4. For CI, export the certificate as a `.p12` and set the secrets `MACOS_CERTIFICATE` (its base64), `MACOS_CERTIFICATE_PASSWORD`, `MACOS_SIGN_IDENTITY`, and for notarization `NOTARY_APPLE_ID`, `NOTARY_TEAM_ID` and `NOTARY_PASSWORD`. The release job makes a keychain for the run; without the secrets it signs ad hoc and says so.

Once a copy signed by a team runs, an update in place takes only an app signed by the same team. Going from ad hoc to a Developer ID is taken; going back is refused.

**Windows** files carry no Authenticode signature, so SmartScreen warns once (OQ-057). Linux packages are not signed for a package repository.

### Updating in place (SET-008)

`internal/engine/selfupdate.go` downloads and checks; `update.go` in each platform package puts the file in place; `EngineService.InstallUpdate` starts the new copy and quits. To try it without GitHub, run a development build with `FREELOOP_RELEASE_API=http://127.0.0.1:<port>/`, a server that answers with a release's JSON (`tag_name`, `html_url`, and `assets` with `name`, `browser_download_url` and `size`) and serves the files from the same address; a shipped build ignores the switch. The signature is still checked against `Keys`, so the stand-in's files must be signed with the project's key. `cmd/freeloop/update_mac_test.go` does all of it with a key of its own (`Options.ReleaseKeys`, which the app never sets): a signed release on a stand-in server, a real disk image, and a bundle replaced by the system's programs.

A copy updates from the file of its kind: `Freeloop.dmg`, `Freeloop-<version>-windows-<arch>-portable.zip` (an installed copy too), `Freeloop-<version>-linux-<arch>.AppImage`. Renaming those in a release breaks updating for every copy already out; `release.Asset` and its test hold the names.

### Which build is this, and keeping one copy (NFR-REL-006)

The version in `build/config.yml` is the same for every build of a release, so each build also carries its commit. `Taskfile.yml` computes `COMMIT` (`git rev-parse --short=7 HEAD`, plus `+dirty` when `git status --porcelain` is not empty, and nothing outside a repository); the three platforms' `build:*` tasks link it into the binary with `-X .../internal/engine.BuildCommit=…` (the Linux build runs in a container on a copy of the source without `.git`, so `make linux-package` works the stamp out on the host the same way and passes it in as `FREELOOP_COMMIT`, which `build/linux/package.sh` gives the task as `COMMIT`), and the Mac's `create:app:bundle` writes it into the bundle's `Info.plist` as `FreeloopCommit` before signing, so a bundle can be read without starting it. A development build (`DEV=true`) is not stamped; `engine.Build()` then reads Go's own VCS record, which is also what the served build of `make check-app` says. `Build()` feeds Settings (`EngineService.AppBuild`) and the first line of the problem report. A reproducible build keeps working: two clean clones of one commit get one stamp, and a dirty tree says so.

`make install` (`scripts/install.sh`, tested by `cmd/freeloop/install_test.go` in a throwaway repository with a fake build and a temporary home folder) is the Mac's one way to leave one current copy. It quits the app through its bundle identifier and never forces it, refuses to run in a process whose ancestors include the app, moves the old bundle to the Trash before building and back if the build or the check fails, and moves every other bundle with the identifier to the Trash. Its test-only switches (`INSTALL_BUILD`, `LSREGISTER`, `OSASCRIPT`, `INSTALL_SPOTLIGHT`, `INSTALL_QUIT_TRIES`) are listed in its header. The stamp's `git` calls pass `safe.directory='*'`, so a checkout that belongs to another user, as in the Docker image, can still be read.

`make verify-repro REF=<tag>` builds a commit twice from clean clones and compares every file; CI does this for tags. It fails when either build fails or leaves out a file it compares. To check a release yourself, check out its tag and install what `BUILDINFO.txt` names: the same Go (`go.mod`'s toolchain fetches it), Node and Xcode command line tools, since the linker and the SDK shape the binary. Then run `make package SHIPPED=1` (a release's app is the shipped build) and compare `bin/Freeloop.app` with `APP-FILES.sha256`.

`verify-repro` also builds the two Windows exes in both clones and compares them. They are cross-compiled pure Go, so any host produces the same bytes, which can be checked against `WINDOWS-FILES.sha256`. The installers, zips, AppImages and `.deb`s carry timestamps and are not compared. Linux builds are not compared either.

Two things differ by design. A DMG is stamped with the time, so compare the app inside it. A build that carries a Developer ID signature (`SIGN_IDENTITY`; none has yet, OQ-057) is dated, so remove it first (`codesign --remove-signature`) and sign both ad hoc.

`make notices` writes `bin/THIRD_PARTY_NOTICES.txt`, the license and notice files of the same things, which goes in the DMG and the release; the Windows and Linux tasks write their own, which the installer and the zip carry beside the exe and the `.deb` and the AppImage in `/usr/share/doc/freeloop` (the AppImage task takes the file out of the finished AppImage again and compares it). Go's license comes first, from `$(go env GOROOT)/LICENSE`, so it follows the toolchain, and the build fails without it. A package with no license file of its own fails the build too, unless `internal/sbom/licenses/<name>@<version>/` has its text, with a `SOURCE` saying where the text came from, which the notices quote. `@wailsio/runtime` 3.0.0 is the one so far: the MIT license of the Wails repository, from the Wails Go module, which holds the package's source. A new version needs a folder of its own, after a look at its license. Work copied into the source rather than depended on is in no lockfile, so `copied` in `internal/sbom/notices.go` lists it, with its license in `internal/sbom/copied/<name>/` and a `SOURCE` saying what is copied and where the text came from: so far Lucide, whose icon outlines are in `frontend/src/icons.tsx`, its license (with Feather's MIT license for the icons drawn from Feather) taken from Lucide's repository at a pinned release. The notices also say what a platform's packages carry that neither the build information nor the lockfile lists: the AppImage the build image's GTK, WebKitGTK and the libraries and data files they use, with each package's Debian copyright file under `usr/share/doc`, and where their source is (below), and the Windows installer Microsoft's WebView2 bootstrapper.

**The source of what the AppImage carries (OQ-059).** linuxdeploy and its GTK plugin copy GTK 3, WebKitGTK 4.1 and what they use from the build image's Ubuntu packages into the AppImage: libraries, GTK and gdk-pixbuf modules, WebKit's helper programs, and also every GObject typelib and GSettings schema the image has, some from packages installed only for the build or the tests (`gnome-keyring`, the `gir1.2-*` packages the `-dev` packages pull in). Many are under the LGPL, which asks for the source to come with the object code. `build/linux/sources.sh` finds the package of every file in the AppImage from dpkg's file lists: a library by the real name of the file the system has under the name linuxdeploy gave it, in each folder it may have come from, and a file in `usr/share/doc/<package>` by its folder. A file no package has fails the build, unless `ours()` there lists it as Freeloop's or the build's (`AppRun`, the GTK plugin's hook, the caches it makes); so does a package that is not installed. In the appimage task it copies in each package's copyright file that linuxdeploy left out: it copies those of libraries only, and misses some of those too (libbz2, libcap2, libdbus-1-3, libkeyutils1, liblzma5, libpcre3 and libselinux1, whose files dpkg lists under `/lib`). Then `package.sh` has it fetch each package's source package at the version installed (`apt-get source --only-source --print-uris <source>=<version>`, which names the files and their checksums from the deb-src indexes the Dockerfile fetches in the same step as the packages and keeps, so a kept image still names what it installed). Each file comes from the archive the image installed from or, once Ubuntu has replaced that version there, from Launchpad, which keeps every version, and is checked against the index's checksum. The result is `Freeloop-<version>-linux-<arch>-sources.tar`: a folder per source package with its `.dsc` and the files that lists, and `SOURCES.txt`, which gives each package, its version, its source and the files of the AppImage it gave. Last, the script works out from the AppImage again what it carries and fails unless the AppImage holds each package's copyright file and the archive holds each one's `.dsc` and every file that lists, with its SHA-256, and nothing else; `sh build/linux/sources.sh check <AppImage> <archive>` in the image runs that alone. The notices name the archive and the release page, and the release publishes it beside the AppImage, in `SHA256SUMS` like every other file. On 2026-11-25 the arm64 archive held 120 packages from 91 source packages, 418 MB (gcc-12's source, 92 MB of it, is there for `libatomic1`); a change in what the AppImage carries changes that, and a file the build makes that no package has must be added to `ours()`.

The bill lists what is in the app: Go modules from the binary's build information, and the frontend's packages from its lockfile without those only its build uses. It does not list the agents a preset downloads when you use it (their versions are in `internal/config/presets.go`), nor the operating system's frameworks.

## Logs and recovery

**After a crash.** `running.json` in the data folder lists the process groups the app has running: commands, agents, MCP servers, syncs and terminals, each with its first process's start time and program name. A clean quit leaves it empty; after a crash or `kill -9`, the next start stops what is still there and logs it (NFR-REL-005, `internal/environment/ledger.go`). A process is stopped only if it still has the recorded start time, so one that later got the same number is never touched.

`logs/freeloop.log` holds the log. Everything through `log` passes the engine's redaction; standard error, which a crash's trace and what libraries and started programs print go to, does not, so a launched app sends it to `logs/stderr.txt` and moves it into the log redacted: whole lines every two seconds, the rest when it quits, and a crash's trace at the next start (`config.Stderr`, `knowSecrets` in `cmd/freeloop/main.go`). A development build keeps its terminal for both. Deleting `freeloop.db` is safe: it is rebuilt from the daily copy, `meta.json` and the transcripts, with projects untrusted unless the copy says otherwise. A data folder takes one copy of the app at a time, so `make dev` beside an installed app needs its own `FREELOOP_HOME`.

## Reading a transcript (NFR-PERF-002)

A session can hold tens of thousands of events, so a question about it is answered from the part that answers it. The store gives four reads: `Events(ctx, sid, after)` and `EventsLimit` start near a seq they are given (the table of seq to offset), `TailEvents` reads the last n, and `ScanBack(ctx, sid, visit)` walks events newest first and stops when `visit` returns true, reading the file from its end in windows of 64 KB growing fourfold. `ScanBack` does not open the transcript, so asking about a session that was released (OQ-053) does not hold its file open again; the others do, and the config watch lets go of a transcript no runtime holds once it has gone a minute unused (`Store.ReleaseUnused`, issue 081). `LastError` is one event read: the row keeps the seq of the last error (`last_error_seq`; 0 for a row from before it, which falls back to `ScanBack`). `Store.ObserveReads` lets a test see every read, and `TestSmallQuestionsDoNotReadWholeTranscripts` fails when attention, activity, live usage, the queue, the AFK tick or the pull request check read a long session from seq 0.

Answering "what was the last X" with `Events(ctx, sid, 0)` and a loop is a mistake; use `ScanBack`. A fold that goes on from where it was (the activity fold, recent usage) reads from the seq it keeps; the activity fold rewinds to the start of the turn its last fold ended in and adds, since a tool call or a question is counted when it ends. At launch `recover` (`runtime.go`) looks at every session's end with `ScanBack`, whatever its row says, since after a power loss the database can be behind the transcript (NFR-REL-001): a session at rest stops the scan at its last status, a session left in a turn is read back to that turn's start, and only that one is written to (`TestRecoverReadsTheTranscriptsEnds`).

These callers still read a whole transcript, each for a reason:

| Caller | Why |
|---|---|
| `export.go`, `fork.go`, `handoff.go` | They copy or render the whole transcript. |
| `runtime.go` `runtimeFor` | Starting a session replays it: rules, history for the built-in loop (`builtin.Restore`), pending handoff. |
| `runcost.go` `sessionCost` | Sums every usage event of a run's sessions, for the Workflows page and an issue's cost, on the user's asking; the AFK tick does not call it. |
| `subagents.go` | A subagent's last reply, once when its task ends; its transcript is short. |
| `stuck.go` `HandOff` | The user's last message across turns, on the user's asking. |
| `worktreescripts.go` `containerStarted` | Whether an `env_health` event with a container exists anywhere, when a session is archived. |
| `store/work.go` `foldWorkSession` | The commits and their usage per turn are folded whole, a session at a time, within a time budget (GUI-051). It should go on from `work_seq` as the activity fold does. |
| `ScanBack` that finds nothing | A session with no pull request or no agent message is read to its first line. |

## A public repository

The repository went public on 2026-11-13, with all of its history. What that asks of anyone committing:

1. **Commit identities.** Every commit carries its author's name and email, and both are public. Set `user.email` for this repository to the address meant to be seen (GitHub's `noreply` address) before committing. A commit with another address can only be changed by rewriting history (`git filter-repo --mailmap`) and force-pushing, which changes every later commit's hash, including those the roadmap quotes.
2. **No secrets, no personal data.** Keys in tests are made up and look it (`ghp_FAKE…`); a real one in a commit is public at once and must be revoked, not only removed. The same for home paths, addresses and machine names in logs pasted into documents.
3. **The account's name.** The repository is `NiksSolutions/FreeLoop`; the account was `FinanceNik` until 2026-11-13. Every address the app uses names the new one: the update check, the release downloads it accepts (`releaseDownloads` in `internal/engine/selfupdate.go`, which refuses the old name, since anyone could take it), and the links sent to OpenRouter, MCP sign-ins and push services. Three things keep the old name on purpose: the Go module path `github.com/FinanceNik/Freeloop` (changing it rewrites every import, and the app is not imported); the app's identifier `io.github.financenik.freeloop`, which the Keychain items, the Mac's updater and an installed app go by; and commit addresses, whose `91248623+…@users.noreply.github.com` goes by the account's number.
4. **Private vulnerability reporting**, which `docs/SECURITY.md` points people to, is a switch in the repository's settings (Security → Private vulnerability reporting). On 2026-11-13 it was still off, so a reporter had no private route; the user turned it on on 2026-11-22. On 2026-11-22 the user left it off; until it is on, `docs/SECURITY.md`, `CODE_OF_CONDUCT.md` and the troubleshooting help name a route a stranger cannot take.

## Writing your own harness

To build an agent of your own rather than wrap an existing one (HRN-011, EXT-003), start from a template: Profiles → "New harness…", give it a name, pick Python (standard library only) or Go (on `github.com/coder/acp-go-sdk`) and a folder. Freeloop writes the agent into `<folder>/<name>/`, registers a preset that runs it (`python3 <dir>/agent.py`, or `go -C <dir> run .`) and opens the agent file in your editor. Then:

1. Start a session with it from the new-session form. As written the agent says "You said: …" back, and `read <path>` shows a tool call that asks Freeloop for a file.
2. Replace `respond` in `agent.py` or `main.go` with your agent: call a model, use the client's methods for files, commands and permission requests (each goes through Freeloop's broker), stream text with `say`.
3. Run its test (`python3 test_agent.py` or `go test ./...`), which plays the client over the protocol the way Freeloop does.
4. Save and send the next message: the preset watches the folder (`watch:`), so an idle session starts the agent again with your code.

The templates live in `internal/harness/templates` as `.tmpl` files; their tests run in `make test`.

## Adding an environment

**A configuration** of an existing kind is a file `environments/<id>.yaml` (`config.Environment`): `kind` (`local`, `docker` or `ssh`), variables in `env`, `secrets` as `keychain://` references, `disabledTools`, `defaultMode`, environment-scope `rules`, and for Docker `image` or `devcontainer: true`, `setup` and `health`. The Environments page edits the same file.

**A new kind** implements `environment.Environment` (`internal/environment`), and `environment.Spawner` if agents and MCP servers should run in it:

- Every file access goes through the `Guard` the engine passes in (`Policy.Guard`), so protected paths hold whatever the harness does. `Local` is the reference; `Docker` shows how a remote kind keeps files on the host and runs processes elsewhere.
- `Exec` honours `ExecSpec`: the timeout (and ends the process tree when it fires or the context is cancelled), the output cap, `Stdin` and `SeparateStderr` (hooks rely on both), and variables passed without exposing values on a command line.
- Add the kind to `config.Environment.Validate`, build it in `Engine.runtimeFor` (`internal/engine/runtime.go`, see `dockerEnv`), and stop or remove what it starts with the session.
- Keep the app's own git commands on the host (`runtime.host`), and keep anything the host reads and acts on (the project's `.freeloop/`, `.git/config`, hooks) out of the reach of commands in the environment.
- Run git through `git`, `gitOK` or `gitRun` (`internal/engine/git.go`, `changes.go`), whose environment (`gitEnv`) has git read every path literally (`GIT_LITERAL_PATHSPECS`): a file an agent named `*.bak` or `:^x` is only itself. A call that needs pathspec magic such as `:(exclude)`, or runs `check-ignore`, which refuses the literal setting, adds `gitPatterns` and says why; it then names only the app's own paths, or keeps a project's names from being read as patterns (the SSH sync puts `./` before each).

## The native sandbox

`config.Environment.Sandbox` turns it on (ENV-009). `internal/engine/sandbox.go` decides what a session's commands reach, `environment.Local` wraps `Exec` with a `Confiner`, and `internal/platform/darwin/seatbelt.go` is the only macOS-specific part, as `internal/platform/linux/bubblewrap.go` is the only Linux one; Windows has no `Confiner` yet, and a sandboxed environment is refused there (OQ-044). Only `Exec` is confined; `Spawn` is not, so agents and MCP servers stay outside. A caller that runs a command itself sets `permission.Request.Contained`, which is what lets the broker skip the approval. Never set it for a request an agent will carry out on its own. If a tool fails in the sandbox, first look for what it writes under home: most fixes are a variable in `SandboxCaches` or a folder in `sandboxTools`. A package manager that fails because a package ships an `AGENTS.md` or `.envrc` (`permission.ReadFromSubfolders`, kept at any depth) needs its folder in `environment.InstalledDirs`. Add anything that closes a way out to `TestSeatbeltRefuses`, with a control if the refusal could have another cause, and on Linux to the tests in `bubblewrap_test.go`, which `make linux-test-sandbox` runs. A host list (ENV-010) adds `netguard.Egress`: its variables are in `environment.ProxyEnv`, and `FREELOOP_SANDBOX_NET=1 go test ./internal/platform/darwin` tries real tools against the real internet.

## A prompt in the terminal (GUI-054)

The Terminal tab runs the user's own login shell, interactive, so it reads their shell configuration and shows their prompt; the app sets nothing up. For Starship on a Mac: `brew install starship`, then `eval "$(starship init zsh)"` in `~/.zshrc`, and a new terminal tab. Its icons need a Nerd Font: install one and choose it as the code font in Settings → Appearance (the menu lists the common ones when present; any family name can be typed), or use `starship preset plain-text-symbols -o ~/.config/starship.toml`, which needs none.

Every terminal has `TERM_PROGRAM=Freeloop` and `TERM_PROGRAM_VERSION`, so a shell configuration can do something else in the app's narrow panel than in a terminal window:

```sh
# ~/.zshrc
if [ "$TERM_PROGRAM" = Freeloop ]; then
  export STARSHIP_CONFIG=~/.config/starship-freeloop.toml   # a shorter prompt
fi
eval "$(starship init zsh)"
```

An agent's commands run through a shell that is not interactive, which does not read `~/.zshrc`, and do not get these variables: a prompt never reaches a model. A Docker session's terminal is the container's shell, with the container's configuration. The variables are `terminalVars` in `internal/environment/terminal.go`; widths are counted by Unicode 11 (`countWide` in `frontend/src/terminal.ts`), without which an emoji in a prompt leaves the cursor a cell off.

## Updating prices

`listPrices` in `internal/config/builtinprices.go` holds the vendors' list prices, with the pages they come from; set `PricesAsOf` when you change them. Add a model's name only: dated names get a row of their own. A model that charges more above a prompt size has `longOver` and a row named with `LongPromptSuffix`, ahead of it. Its calls are counted under that name, so that the sums per model can be priced. A price that changes on a known day gets a row with `from: "YYYY-MM-DD"` above the row it replaces: `config.FindPriceOn` prices a day by the first row that has begun by then, so history keeps the prices it was spent at (the Usage page, budgets, the run comparison and recent usage use it; a session's own live cost in the window, a run's cost and what a commit cost still use the price of today). A row of the user's in `config.yaml` may have `from` too.

Claude Code sessions report tokens per model call through the adapter's raw SDK messages (`internal/harness/acp/calls.go`). Other external agents report at the end of each turn, as ACP has it, and name no model, so they show no cost unless their session names one.

## Adding a token optimizer

An optimizer is a file `optimizers/<id>.yaml` in the data folder, or an entry in `config.BuiltinOptimizers` to ship it. A file with a built-in's ID replaces it:

```yaml
name: RTK
program: rtk                # a name, found the way commands find it; never a path
rewrite: [rewrite]          # arguments before the command to rewrite
rewriteExits: [0, 3]        # exit codes that mean it printed a rewrite
probeCommand: git status    # a known command...
probeWant: rtk git status   # ...and what it must become, which tells it from another program with the same name
version: [--version]        # optional
rewrites: {git: git, cat: read}  # the tools it may rewrite, and its word for each
leaveAlone: [--output]      # optional: options that keep a command from being rewritten
leaveAloneCommands: [git log]  # optional: commands it shortens in a way the reader cannot tell
env:                        # optional: added to every command while it is on; names start with the program's
  RTK_TELEMETRY_DISABLED: "1"
dataEnv:                    # optional: variables pointing at files in the session's own folder
  RTK_DB_PATH: tracking.db
install: brew install rtk   # optional, one line: typed into a terminal for the user to run
```

Account limits (GUI-028) follow the same raw messages as per-call tokens: `rate_limit_event` is in `sdkMessageFilter`, and `internal/harness/acp/limits.go` turns its `unifiedWindows`, whose utilization is a share of one, into a generic `limit_update`, so the frontend knows no vendor. Check that field again when the preset's adapter version changes. An agent on another protocol reports limits by emitting the same event.

The model is told once when an optimizer comes on (`optimizerNote`, through `harness.Prompt.Note`, which the transcript does not show). A built-in optimizer can name `Gain`, the arguments that print its savings as JSON (`parseGain`); a file cannot, so a file's optimizer shows only the count of commands it shortened.

Only a built-in can offer a one-click install, through `Download` in `config.BuiltinOptimizers`: a version and, per architecture, a `.tar.gz` URL and its SHA-256. A file cannot, so no file makes the app fetch anything.

A file runs only after the user approves it on the Settings page, and any change ends that. For the built-in agent Freeloop asks from `/` with `HOME` set to nothing, so the program reads no project's or agent's settings; for an agent's hook it asks from the project with the real `HOME`, so the agent's deny rules count. Only plain lines are asked about, and a rewrite must be `program` and the same command. Before listing a tool in `rewrites`, try it raw and rewritten in identical repositories, and with a copy of the tool planted in the repository, since a program may prefer that copy; that is how the `--output` and `tsc` problems were found. Run the program with what you add through `internal/engine/optimizers.go` before trusting it, under the sandbox too: check that exit codes survive, that refusals stay visible, and where it writes. A variable that stops it reporting home belongs in `Env`. Never use a program's own agent hook: RTK's answers "allow" when a repository's settings say so (OQ-029).

## Adding a workflow

A workflow (WFL-001) is a file `workflows/<id>.yaml` in the data folder, or an entry in `config.BuiltinWorkflows` to ship it; a file with a built-in's ID replaces it. Unknown fields are refused, and so is any mode that asks less than accept edits:

```yaml
name: Plan, slice, run AFK
description: One line for Settings.
backlog: backlog              # optional: the project folder with prds/ and issues/; never .freeloop, .git or a folder other tools act on
skills: [grill-the-brief]     # the skills its stages use, for Settings to show
stages:
  - command: grill            # the slash command; not one of the app's own (ReservedCommands)
    title: Grill the brief
    description: One line for the palette.
    mode: plan                # optional: ask, plan or accept_edits, switched to before the prompt
    skill: grill-the-brief    # optional: must be installed and on, or the stage refuses
    prompt: "Use the skill grill-the-brief... The brief: {{input}}"
  - command: afk
    title: Run the AFK issues
    kind: afk                 # prompt (default), afk, review or cleanup; one of each but prompt
afk:
  mode: accept_edits          # ask or accept_edits
  sandbox: true               # the sandboxed environment where there is one
  maxIssues: 10
  commands: ["git commit *"]  # shell rule patterns offered to allow up front for the run's sessions
  skill: work-an-issue
  prompt: "Your issue is {{issue}}: {{issueText}} ..."
review:
  profile: reviewer           # optional; the run's profile when empty
  focus: "whether it does what {{issue}} asks"
```

A stage's prompt may use `{{input}}` (what followed the command), `{{backlog}}`, `{{issues}}` (the backlog's issues with their state) and `{{commits}}` (the last ten); the AFK prompt and the review's focus also `{{issue}}` and `{{issueText}}`. Anything else is refused when the file loads, so a typo shows in Settings and not in a prompt.

A file's workflow is used only after the user approves it on the Settings page (`ApproveWorkflow`, a mark in `workflowApprovals`), and any change to the file ends that, because its stages switch modes and its run asks for commands to be allowed. Only a built-in workflow ships skills (`internal/config/workflowskills/`, embedded); "Install skills" copies them into the app's store with `freeloop:workflows/<id>` as their source (`InstallWorkflowSkills`), never over a skill of the same name from elsewhere or one the user edited. A file's workflow names skills the user installs from the Skills page.

A stage's prompt goes through `enqueue` as the user's message with `noMentions`, so its `@` words attach nothing, and it is the same for every harness: no stage may need a harness of its own (HRN-001). The engine's side is `internal/engine/workflows.go`; the composer's is `frontend/src/workflows.ts`.

### The backlog and the AFK run

`internal/backlog` parses issue and PRD files and places each issue (done, ready, blocked by an open or missing issue or a cycle); a file it cannot read counts as open and for a person. `internal/engine/backlog.go` reads a backlog only in a trusted project, through `localEnv`, and archives what is finished (`ArchiveBacklog`: `git rm` and a commit of only those paths that names them; git history is the archive).

An AFK run (`internal/engine/afk.go`, `afkruns.json`) is a list of steps moved on by `runAFK`, which the schedule loop calls between two `runQueue` passes, at its tick and whenever a session's status changes (`KickRuns` from `observe`). Each issue is a queue task (`config.Task` with `RunID`, `Mode`, `EnvironmentID`, `Allow` and `ShareWorktreeOf`), so the queue's limits, slots and budgets apply; the first task makes the run's worktree and the rest share it. `Allow` becomes the session's own allow rules: the commands `PrepareAFK` offered that the user ticked, and those the user typed in (`AFKStart.Extra`, checked by `extraCommand`); nothing else may be in it. Done is read from the issue file in the worktree after the session's turn ends, never from what the agent says. Keep the steps a list: parallel runs (WFL-007) will have several working at once.

## A stuck session (HRN-020)

`internal/engine/stuck.go` follows every saved event through the store's `OnAppend` and says a session is stuck, once a turn, when its account limit is rejected, its turn limit is reached, one tool fails three times in a row (refusals do not count), two rewinds happen in a turn, or two turns in a row end in an error. Anything it emits goes out on its own goroutine, since it runs inside the store's append. `HandOff` stops the old turn, ends its pending requests (`Broker.CancelSession`), continues with HRN-012's `SwitchProfile`, records `handed_off` in the old session, and returns the message that carries the last request over; with a profile's `onLimit` it sends that message itself when the turn ends.

## Adding an event type

Add the constant to `internal/event/event.go` (in `ACPTypes` or `FreeloopTypes`) and to `schemas/events.json`, with a `$defs` entry for its data; the schema test checks both lists agree, and the store refuses unknown types. Fold it into the view in `frontend/src/transcript.ts` with a `node --test` case, and decide whether the search index (`internal/store/search.go`) and the Markdown export (`internal/engine/export.go`) should show it.

## Text in the interface (GUI-048)

Every word Freeloop writes in the window comes from a catalogue in `frontend/src/i18n/`: `en.ts` is the source, `de.ts` and `nl.ts` are typed against it through `translationOf` (`catalogue.ts`). A component calls `t("settings.theme")`, or `t("settings.fontSize", { size })` for a text with a `{placeholder}`; an entry with `one` and `other` forms is a plural, picked by `count` through `Intl.PluralRules`. Text with an element in it, such as `<code>` or a link, goes through `tNodes` (`i18nNodes.tsx`), so each language puts the element where its word order needs it. A table of labels holds catalogue keys (`PlainKey`) and translates where it renders, never at load, so a change of language shows at once. What a model, an agent or a file wrote is shown as given, and so are names: the language names in the picker, file names, tool names, and the modes, commands, workflows, skills and profiles an agent or a file names. The app's own permission modes are named by `modeName(id)` in `commands.ts`, which shows a mode it does not know as given. Text sent to a model or an agent, such as a review's message, stays English. An error from the engine is shown as it came, after a translated heading (`errorHeading` in `errorlist.ts`, or a key such as "Could not list models: {error}").

To add a string, add it to `en.ts` and to `de.ts` and `nl.ts`; `tsc` fails until all three have it with the same placeholders. German and Dutch address no one: an infinitive or the passive instead of du/Sie or je/u (`i18n.test.ts` checks), and Commit, Branch, Token, Prompt and Worktree stay English. `i18nSource.test.ts` reads every component and module in `frontend/src` but the tests and the files in its `EXEMPT` list, and fails on English written into them. To add a language, add its catalogue, its entry in `LANGUAGES` and `CATALOGUES` (`i18n.ts`), and its value to `config.Languages`.

Numbers, dates and times follow the language too. `locale()` in `i18n.ts` is the language in force as a BCP 47 tag, in the region the system prefers for it when its list has one (`en-GB`, `de-AT`), so a British Mac keeps its 24-hour clock in English. Every `toLocaleString`, `toLocaleDateString`, `toLocaleTimeString` and `Intl` formatter takes it as its first argument, never `[]` or a fixed `"en"`, and `i18nSource.test.ts` fails on one that does not. `numberFormat(options)` is a number formatter for it, kept per locale and options; a number in a `{placeholder}` is written through it. The app's own formatters build on these: `compact` and `formatTokens` (7.9M, 7,9 Mio., 7,9 mln.), `formatCost` (always US dollars, as provider prices are: $146.51, 146,51 $), `timeLabel` for a chart's axis (6:30p, 18:30) and `shortTokens` for a pane's header, which keeps k and M with the locale's decimal sign. A value written with `t()` or a formatter and kept by `useMemo` or `memo` (the transcript's `viewOf`, a list of commands, a tool card) needs `locale()` among what it depends on, or it keeps the old language until something else changes.

**Pictures in the help pages (GUI-047).** A line that is only `![what it shows](name)` shows `frontend/src/help/shots/<language>/<name>.webp`, the reader's language's own screenshot; a name, never an address, so the parser that also reads agents' replies loads nothing from anywhere, and only the help screen gives it pictures (`MarkdownPictures` in `Markdown.tsx`). A translated page shows the same pictures as the English one, with its own words for them. `make help-shots` (`scripts/helpshots.sh`, a Mac with `cwebp` from Homebrew's `webp`, about two minutes) makes every one from the app itself, kept as lossless WebP, the same pixels in about a third of a PNG's bytes, since every download carries them (2026-12-04: 12 MB of PNG became about 3.5 MB; WebKit, WebView2 and WebKitGTK, whose libraries the AppImage carries, each show WebP, though no Linux desktop has shown one yet): the served build on made-up data in the dark theme, once per language, with a scripted agent (`scripted.Showcase`) under a provider named as a reader's would be. Its steps (`scripts/helpshots/shots.js`) find their way by the help pages' own buttons and by classes, not by words, so they run the same in each language. The data and the projects are in `/Users/Shared`, made and removed by the script, so the paths shown are a reader's kind and say nothing of the machine they were made on. After a change to a screen a page shows, run it again and look at the pictures before committing them; `help.test.ts` fails on a picture a page shows that is missing in a language, and on one no page shows.

## Accessibility

Pure rules are in `frontend/src/a11y.ts`, and `a11y.test.ts` computes the contrast of every text colour on every surface in each theme. To keep it true: define colours as theme tokens, never dim text with `opacity`, and size text in `rem` (`calc(12rem / 14)` is 12 at the default), so the Font size setting reaches it. A dot, colour or icon that carries meaning also needs words, in `.sr-only` if they would clutter the view. `aria-label` on a plain `div` or `span` is ignored: give it a role.

To check with VoiceOver (⌘F5), which no test can replace:

1. Move through the sidebar with Tab: each session says its title and status, and opening one says its title.
2. Open Board, Usage and Settings: each is announced, and the next Tab lands in it.
3. From the top of the page, the first Tab offers "Skip to the main content".
4. Send a message and jump by heading (VO+⌘H): you hear "You" and "Agent" before each message.
5. When the agent asks: you hear "Approval needed", the card says "Waiting for your approval", and Y and N answer it.
6. Tool cards say Done, Failed or Running before their titles.
7. Type `@` in the message box and use the arrows: each entry is read with its place in the list.
8. In the panel, use the arrows across the tabs: they move focus without opening anything, and Return opens one.
9. In the Terminal tab, type a command and hear the output; Shift+Esc leaves it.
10. Open ⌘K, and a picture at full size: Tab stays inside, and Escape returns you to where you were.
11. On Usage, the arrows walk the chart's columns, and "Show as a table" reads the same data. On its Activity tab, the arrows walk the weekday-and-hour cells, and each says its count.
12. Press ⌘+ and ⌘-: the text changes, you hear its size, and ⌘0 still opens Needs attention.

## Every change

- Name the requirement IDs in the commit message; IDs are stable and never renumbered.
- Change the documents in the same commit when the code proves them wrong, and keep the "As built" notes in ARCHITECTURE.md current.
- A decision the documents do not settle goes to [OPEN_QUESTIONS.md](OPEN_QUESTIONS.md) with options and a recommendation.
- Ask before adding a dependency; npm dependencies stay few and pinned.
