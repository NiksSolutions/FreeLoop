#!/bin/sh
# Makes the help pages' screenshots (GUI-047) from the app itself: the served build on
# scratch data, in the dark theme, once for each language, so each language's pages show
# the app in its own words. The data is made up here; the agent is the scripted demo,
# under a provider of its own, so no key and no network are needed. The steps and what
# each picture shows are in helpshots/shots.js, which shares the app check's helpers
# (appcheck/lib.js) and driver (appcheck/drive.swift). The pictures go to
# frontend/src/help/shots/<language>/; read them before committing.
#
#   scripts/helpshots.sh            every language
#   scripts/helpshots.sh de         one
set -eu
HERE=$(cd "$(dirname "$0")" && pwd)
ROOT=$(dirname "$HERE")
PORT=${HELPSHOTS_PORT:-34395}
LANGS=${*:-en de nl}
WORK=$(mktemp -d "${TMPDIR:-/tmp}/freeloop-helpshots.XXXXXX")
# The pictures show paths, so the data and the projects are where a reader's could be,
# and say nothing of this computer: made here, and removed again afterwards.
SHARED=/Users/Shared
HOME_DIR="$SHARED/Freeloop"
P="$SHARED/Projects"
# A home folder of its own too, so no path under the real one (a cache, a log) shows.
FAKE_HOME="$SHARED/Home"
# The pictures are kept as lossless WebP: the same pixels in about a third of a PNG's
# bytes, which every download carries.
command -v cwebp >/dev/null || { echo "make help-shots needs cwebp: brew install webp" >&2; exit 2; }
for d in "$HOME_DIR" "$HOME_DIR-demo" "$P" "$FAKE_HOME"; do
  [ ! -e "$d" ] || { echo "$d is there already; move it away first" >&2; exit 2; }
done
pid=
cleanup() {
  [ -z "$pid" ] || kill "$pid" 2>/dev/null || true
  rm -rf "$WORK" "$HOME_DIR" "$HOME_DIR-demo" "$P" "$FAKE_HOME"
}
trap cleanup EXIT INT TERM

(cd "$ROOT/frontend" && npm run build >/dev/null 2>&1)
(cd "$ROOT" && go build -tags server -o "$WORK/freeloop" ./cmd/freeloop) 2>&1 | grep -v -e 'ld: warning' -e '^# ' || true
swiftc -O "$HERE/appcheck/drive.swift" -o "$WORK/drive" 2>&1 | grep -v warning || true
APP="$WORK/freeloop"

# words LANG KEY: the made-up data's words in the language being shot.
words() {
  case "$1:$2" in
    en:login) echo "Add a login page" ;; de:login) echo "Anmeldeseite hinzufügen" ;; nl:login) echo "Inlogpagina toevoegen" ;;
    en:flaky) echo "Fix the flaky date test" ;; de:flaky) echo "Wackeligen Datumstest beheben" ;; nl:flaky) echo "Wankele datumtest repareren" ;;
    en:readme) echo "Update the README" ;; de:readme) echo "README aktualisieren" ;; nl:readme) echo "README bijwerken" ;;
    en:client) echo "Refactor the API client" ;; de:client) echo "API-Client umbauen" ;; nl:client) echo "API-client herstructureren" ;;
    en:search) echo "Add search to the catalogue" ;; de:search) echo "Suche im Katalog ergänzen" ;; nl:search) echo "Zoeken in de catalogus toevoegen" ;;
    en:dark) echo "Support a dark theme" ;; de:dark) echo "Dunkles Design unterstützen" ;; nl:dark) echo "Donker thema ondersteunen" ;;
    en:prices) echo "Show prices with VAT" ;; de:prices) echo "Preise mit MwSt. zeigen" ;; nl:prices) echo "Prijzen met btw tonen" ;;
    en:ask) echo "Add a login page with fields for the name and the password." ;;
    de:ask) echo "Füge eine Anmeldeseite mit Feldern für Name und Passwort hinzu." ;;
    nl:ask) echo "Voeg een inlogpagina toe met velden voor de naam en het wachtwoord." ;;
  esac
}

# A committed project in $1 with a README.
project() {
  mkdir -p "$1"
  git -C "$1" init -q -b main
  printf '# %s\n\nA small example project.\n' "$(basename "$1")" > "$1/README.md"
  git -C "$1" add .
  git -C "$1" -c user.name=FreeLoop -c user.email=help@example.com commit -q -m "First commit"
}

# issue DIR N TITLE STATUS TYPE: a backlog issue (WFL-004).
issue() {
  mkdir -p "$1/backlog/issues"
  printf -- '---\ntitle: %s\nstatus: %s\ntype: %s\nblockedBy: []\n---\n\n## What\n%s.\n' "$3" "$4" "$5" "$3" > "$1/backlog/issues/00$2-issue-$2.md"
}

start_app() {
  "$APP" >"$1" 2>&1 &
  pid=$!
  i=0
  until "$APP" sessions >/dev/null 2>&1; do
    i=$((i + 1))
    [ $i -lt 100 ] || { echo "the app did not start:" >&2; tail -5 "$1" >&2; exit 2; }
    sleep 0.2
  done
}

# turns SID N TEXT: N turns of the agent on TEXT, each request approved.
turns() {
  n=0
  while [ $n -lt "$2" ]; do
    "$APP" prompt "$1" "$3" >/dev/null 2>&1 &
    p=$!
    while kill -0 "$p" 2>/dev/null; do
      for r in $("$APP" approvals 2>/dev/null | grep -o 'perm_[0-9_]*'); do "$APP" approve "$r" >/dev/null 2>&1 || true; done
      sleep 0.05
    done
    n=$((n + 1))
  done
}

for lang in $LANGS; do
  DATA="$WORK/$lang"
  rm -rf "$HOME_DIR" "$HOME_DIR-demo" "$P" "$FAKE_HOME"
  mkdir -p "$DATA" "$FAKE_HOME"
  export HOME="$FAKE_HOME" FREELOOP_HOME="$HOME_DIR" FREELOOP_DEV_SECRETS=memory WAILS_SERVER_PORT="$PORT"
  mkdir -p "$FREELOOP_HOME"
  cat > "$FREELOOP_HOME/config.yaml" <<YAML
ui:
  onboarded: true
  language: $lang
  theme: dark
remote:
  port: $((PORT + 1))
YAML
  # The agent is scripted (scripted.Showcase: adding a login page), under a provider
  # and model as a reader's would be, so the usage pages price it; no development
  # providers are listed. And a local model, which nothing here calls.
  cat > "$FREELOOP_HOME/providers.yaml" <<'YAML'
version: 1
providers:
  - id: showcase
    name: Anthropic
    type: scripted
    defaultModel: claude-sonnet-5-5
  - id: ollama
    name: Ollama
    type: ollama
    defaultModel: qwen3:8b
YAML
  cat > "$FREELOOP_HOME/rules.yaml" <<'YAML'
version: 1
rules:
  - effect: deny
    tool: shell
    command: git push *
  - effect: deny
    tool: shell
    command: rm -rf *
  - effect: deny
    tool: edit_file
    path: "**/.env*"
YAML
  cat > "$FREELOOP_HOME/mcp.yaml" <<'YAML'
version: 1
servers:
  - id: github
    name: GitHub
    transport: http
    url: https://api.githubcopilot.com/mcp/
    enabled: true
  - id: files
    name: Files
    transport: stdio
    command: npx
    args: ["-y", "@modelcontextprotocol/server-filesystem@2025.8.21", "~/Documents"]
    enabled: true
YAML
  for s in "release-notes:Write release notes from the commits since the last tag." \
    "write-tests:Write focused unit tests for a change, one behaviour each." \
    "explain-code:Explain a piece of code to someone new to the project."; do
    name=${s%%:*}
    mkdir -p "$FREELOOP_HOME/skills/$name"
    printf -- '---\nname: %s\ndescription: %s\n---\n\nSteps for %s.\n' "$name" "${s#*:}" "$name" > "$FREELOOP_HOME/skills/$name/SKILL.md"
  done

  start_app "$DATA/app.log"
  project "$P/webshop"
  issue "$P/webshop" 1 "$(words "$lang" search)" open afk
  issue "$P/webshop" 2 "$(words "$lang" dark)" open human
  issue "$P/webshop" 3 "$(words "$lang" prices)" done afk
  git -C "$P/webshop" add . && git -C "$P/webshop" -c user.name=FreeLoop -c user.email=help@example.com commit -q -m "Backlog"
  # Its own command says whether every field of its pages has a label, for the project's
  # check (HRN-024), which shots.js sets.
  printf 'test:\n\t@! grep -Hn "<input" *.html | grep -v "<label" || { echo "FAIL: a field has no label"; exit 1; }\n\t@echo "ok: every field has a label"\n' > "$P/webshop/Makefile"
  git -C "$P/webshop" add . && git -C "$P/webshop" -c user.name=FreeLoop -c user.email=help@example.com commit -q -m "Check the pages"
  project "$P/api"
  project "$P/docs"
  readme=$("$APP" new "$P/docs" -title "$(words "$lang" readme)" -provider showcase -model claude-sonnet-5-5 -mode ask)
  client=$("$APP" new "$P/api" -title "$(words "$lang" client)" -provider showcase -model claude-sonnet-5-5 -mode ask)
  flaky=$("$APP" new "$P/api" -title "$(words "$lang" flaky)" -provider showcase -model claude-sonnet-5-5 -mode ask)
  login=$("$APP" new "$P/webshop" -title "$(words "$lang" login)" -provider showcase -model claude-sonnet-5-5 -mode ask)
  turns "$readme" 2 "$(words "$lang" readme)"
  turns "$client" 3 "$(words "$lang" client)"
  turns "$flaky" 1 "$(words "$lang" flaky)"
  # The session the pictures look into asks once and waits for its first approval, for
  # the conversation, the approval card, Needs attention and the sidebar.
  "$APP" prompt "$login" "$(words "$lang" ask)" >/dev/null 2>&1 &

  OUT="$ROOT/frontend/src/help/shots/$lang"
  mkdir -p "$OUT"
  { echo "const shotTitles = { login: \"$(words "$lang" login)\", flaky: \"$(words "$lang" flaky)\" };"; cat "$HERE/appcheck/lib.js" "$HERE/helpshots/shots.js"; } > "$DATA/shots.js"
  status=0
  # As wide as the sidebar, the settings list and a page of 680 points: the pictures are 680
  # wide at most, and a wider page would be scaled, which blurs it and doubles its bytes.
  HELPSHOTS_DIR="$OUT" APPCHECK_WIDTH=1152 APPCHECK_HEIGHT=760 APPCHECK_DEADLINE=300 "$WORK/drive" "http://localhost:$PORT/" "$DATA/shots.js" || status=$?
  kill "$pid" 2>/dev/null || true
  wait "$pid" 2>/dev/null || true
  pid=
  [ "$status" = 0 ] || { echo "the $lang shots failed" >&2; tail -20 "$DATA/app.log" >&2; exit "$status"; }
  for png in "$OUT"/*.png; do
    [ -e "$png" ] || continue
    cwebp -quiet -lossless -z 9 -metadata none "$png" -o "${png%.png}.webp" && rm "$png"
  done
  echo "$lang: $(ls "$OUT" | wc -l | tr -d ' ') pictures, $(du -sh "$OUT" | cut -f1)"
done
