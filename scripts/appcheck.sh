#!/bin/sh
# Drives the real interface on the real engine in a real WebKit view, on scratch data,
# with the demo provider: what the unit tests cannot see. Bugs it was written for lived
# only in WebKit or between the page and the engine: confirm() answering no, the view
# no longer following an agent, a setting that never saved. The scenario is in
# appcheck/scenario.js. A second pass runs appcheck/lived-in.js on a data folder set up
# as a user's is after weeks (appcheck/lived-in.sh), since some bugs show only there.
# Both share appcheck/lib.js. Needs no key and leaves the login keychain alone.
#
# It runs the served build, since a packaged app cannot be scripted, so a native dialog
# is the one thing not covered: the scenario answers that call itself.
#
#   scripts/appcheck.sh
#
# APPCHECK_SLOW=1 runs the app and the page at background priority, on the slow cores,
# about as slow as CI's runner: a failure seen only there shows here too. Its scenarios
# get twice the time, unless APPCHECK_DEADLINE says how long.
set -eu

HERE=$(cd "$(dirname "$0")" && pwd)
ROOT=$(dirname "$HERE")
PORT=${APPCHECK_PORT:-34391}
DATA=$(mktemp -d "${TMPDIR:-/tmp}/freeloop-appcheck.XXXXXX")
# FREELOOP_DEV_VOICE: dictation answers with a fixed text and records a tone, as the
# check has no microphone and no speech model (GUI-050).
export FREELOOP_HOME="$DATA/home" FREELOOP_DEV=1 FREELOOP_DEV_SECRETS=memory FREELOOP_DEV_VOICE=scripted WAILS_SERVER_PORT="$PORT"
# What Attach takes in the served build, which has no file picker (SES-019): a CSV too
# large to paste, which the engine copies into the project, and a short note.
mkdir -p "$DATA/attach"
awk 'BEGIN { for (i = 0; i < 40000; i++) printf "%d;row %d;%d\n", i, i, i * 7 }' > "$DATA/attach/export.csv"
printf 'a short note\n' > "$DATA/attach/note.md"
export FREELOOP_DEV_ATTACH="$DATA/attach/export.csv:$DATA/attach/note.md"
# What "Add a folder…" takes in the served build, which has no folder picker (ENV-011).
mkdir -p "$DATA/library"
export FREELOOP_DEV_FOLDER="$DATA/library"
mkdir -p "$FREELOOP_HOME"
# What "Update prices" fetches (PRV-018), served by a stand-in for GitHub.
export FREELOOP_DEV_PRICE_LIST="http://127.0.0.1:$((PORT + 2))/"
# English whatever the computer prefers, so the checks read the words they look for.
cat > "$FREELOOP_HOME/config.yaml" <<YAML
ui:
  onboarded: true
  language: en
# The phone server (GUI-052) on a port of the check's own, not the one an installed
# app may answer on.
remote:
  port: $((PORT + 1))
YAML
cat > "$FREELOOP_HOME/providers.yaml" <<'YAML'
version: 1
providers:
  - id: stand-in
    name: Stand-in
    type: scripted
YAML
# The profile an AFK run's sessions take in the workflow's step (WFL-005): the default
# profile names no provider here.
mkdir -p "$FREELOOP_HOME/profiles"
cat > "$FREELOOP_HOME/profiles/afk-demo.yaml" <<'YAML'
name: AFK demo
provider: demo
model: scripted
YAML
# A paired phone that turned notifications on (issue 027): Settings, Phone lists it so.
# And the phone the phone pass drives (issues 057, 058), seen today, so its key is good:
# PHONE_KEY is 32 bytes, 1 to 32, made for this check only; tokenHash is their SHA-256.
# Its passkey (OQ-052), for phone.test, the name scenario.js and phone-on.js set, was last
# shown 19 hours ago, so its first message asks for it again; PASSKEY_JWK is its private
# key, made for this check only, which the stand-in authenticator signs with
# (appcheck/phone-authenticator.js). And a phone paired before passkeys, with none:
# OLD_PHONE_KEY is 32 bytes, 33 to 64.
PHONE_KEY=AQIDBAUGBwgJCgsMDQ4PEBESExQVFhcYGRobHB0eHyA
OLD_PHONE_KEY=ISIjJCUmJygpKissLS4vMDEyMzQ1Njc4OTo7PD0-P0A
PASSKEY_ID=Y2hlY2staXBob25lLXBhc3NrZXk
PASSKEY_SPKI=MFkwEwYHKoZIzj0CAQYIKoZIzj0DAQcDQgAEQCQjD025HTclKVfV6eYrWU3ej4pF9pHjdX19UZnM_Bl1GYf2NdVrXKRILOo0u59T4fNWhj7MxXsYF6pp_YxriA
PASSKEY_JWK='{"kty":"EC","crv":"P-256","x":"QCQjD025HTclKVfV6eYrWU3ej4pF9pHjdX19UZnM_Bk","y":"dRmH9jXVa1ykSCzqNLufU-HzVoY-zMV7GBeqaf2Ma4g","d":"bmLQMAqKBOUD5aQThVnKZSE0OdDrw3mFo6UPbOHfbik"}'
now=$(date -u +%Y-%m-%dT%H:%M:%SZ)
checked=$(date -u -v-19H +%Y-%m-%dT%H:%M:%SZ)
cat > "$FREELOOP_HOME/devices.json" <<JSON
[{"id":"dev_0000000000000001","name":"Check phone","tokenHash":"00","paired":"2026-11-01T10:00:00Z","lastSeen":"2026-11-01T10:00:00Z","push":{"endpoint":"https://fcm.googleapis.com/fcm/send/check","p256dh":"x","auth":"y"}},
 {"id":"dev_0000000000000002","name":"Check iPhone","tokenHash":"ae216c2ef5247a3782c135efa279a3e4cdc61094270f5d2be58c6204b7a612c9","paired":"$now","lastSeen":"$now",
  "passkey":{"id":"$PASSKEY_ID","publicKey":"$PASSKEY_SPKI","algorithm":-7,"rpId":"phone.test","signCount":0,"added":"$checked","checked":"$checked"}},
 {"id":"dev_0000000000000003","name":"Check old iPhone","tokenHash":"7eee5800ddcd3b3cc9fd047831cd8536e3c3f57f44d746f515da93f048ee9e91","paired":"$now","lastSeen":"$now"}]
JSON

. "$HERE/appcheck/lived-in.sh"

pid=
prices_pid=
# What a run leaves to read afterwards: the app's log, the scenario's lines and a picture
# of each failed check. CI uploads it when the check fails.
OUT=${APPCHECK_OUT:-$ROOT/bin/appcheck}
rm -rf "$OUT"
mkdir -p "$OUT/shots"
export APPCHECK_SHOTS="$OUT/shots"
# What the check is doing, for a run that stops before a check failed.
stage="building the app"
cleanup() {
  code=$?
  [ -z "$pid" ] || kill "$pid" 2>/dev/null || true
  [ -z "$prices_pid" ] || kill "$prices_pid" 2>/dev/null || true
  cp "$DATA/app.log" "$OUT/app.log" 2>/dev/null || true
  cp "$DATA/app-phone.log" "$OUT/app-phone.log" 2>/dev/null || true
  cp "$DATA/lived-in.log" "$OUT/app-lived-in.log" 2>/dev/null || true
  # On GitHub's runner the failed checks become the job's annotations, which anyone can
  # read; its log needs the repository's admin.
  [ "$code" -eq 0 ] || [ -z "${GITHUB_ACTIONS:-}" ] || "$HERE/appcheck/annotate.sh" "$OUT" "$stage" || true
  rm -rf "$DATA"
}
# A signal ends the run: cleanup alone, which removes $DATA, let the script go on without
# it and fail checks that had nothing to read.
trap cleanup EXIT
trap 'exit 130' INT
trap 'exit 143' TERM

node "$HERE/appcheck/pricelist.ts" "$((PORT + 2))" &
prices_pid=$!

(cd "$ROOT/frontend" && npm run build >/dev/null 2>&1)
(cd "$ROOT" && go build -tags server -o "$DATA/freeloop" ./cmd/freeloop) 2>&1 | grep -v -e 'ld: warning' -e '^# ' || true
(cd "$ROOT" && go test -c -o "$DATA/agent" ./internal/harness/acp) 2>&1 | grep -v -e 'ld: warning' -e '^# ' || true
swiftc -O "$HERE/appcheck/drive.swift" -o "$DATA/drive" 2>&1 | grep -v warning || true

APP="$DATA/freeloop"
# start_app starts the app on $FREELOOP_HOME, logging to $1, and waits for it.
start_app() {
  ${APPCHECK_SLOW:+taskpolicy -c background} "$APP" >"$1" 2>&1 &
  pid=$!
  i=0
  until "$APP" sessions >/dev/null 2>&1; do
    i=$((i + 1))
    [ $i -lt 100 ] || {
      echo "the app did not start:" >&2
      tail -5 "$1" >&2
      printf 'FAIL  the app did not start (%s): %s\n' "${1##*/}" "$(tail -1 "$1")" >> "$OUT/results-start.txt"
      exit 2
    }
    sleep 0.2
  done
}
# restart_app stops the app and starts it again on the same data, logging to $1. A
# transcript the app has open is its own (its last seq and offsets are kept in memory), so
# one written to behind its back is seen only by an app that opens it afterwards.
restart_app() {
  kill "$pid" 2>/dev/null || true
  wait "$pid" 2>/dev/null || true
  pid=
  start_app "$1"
}
stage="setting up the sessions"
start_app "$DATA/app.log"

# GUI-058, ENV-012: a session in the system's sandbox, and one whose agent has a container
# as its sandbox, which kept a program from a host. Neither starts here. First, so that the
# lists of recent sessions are as they were.
mkdir -p "$DATA/projects/held"
"$APP" new "$DATA/projects/held" -title "Check sandbox" -provider demo -model scripted -environment sandboxed >/dev/null
boxed=$("$APP" new "$DATA/projects/held" -title "Check boxed" -profile claude-code -environment sandboxed)
seq=$(($(wc -l < "$FREELOOP_HOME/sessions/$boxed/events.jsonl") + 1))
printf '{"v":1,"seq":'$seq',"ts":"2026-01-01T00:00:00Z","sid":"%s","type":"notice","data":{"message":"refused","host":"registry.npmjs.org"}}\n' "$boxed" >> "$FREELOOP_HOME/sessions/$boxed/events.jsonl"

# One on Demo small, whose model takes an effort, for the session's Settings tab
# (GUI-055). Made early, so it is among the oldest and takes no other session's place in the
# lists of recent sessions the steps pick from.
mkdir -p "$DATA/projects/settings"
"$APP" new "$DATA/projects/settings" -title "Check settings" -provider demo-small -model small >/dev/null

# A session whose transcript holds a tool call that cannot be drawn (its tool is a number,
# which a model or a hand-edited file could put there): its pane must fail alone (GUI-017).
mkdir -p "$DATA/projects/boom"
git -C "$DATA/projects/boom" init -q
boom=$("$APP" new "$DATA/projects/boom" -title "Check boom" -provider demo -model scripted)
seq=$(($(wc -l < "$FREELOOP_HOME/sessions/$boom/events.jsonl") + 1))
printf '{"v":1,"seq":'$seq',"ts":"2026-01-01T00:00:00Z","sid":"%s","type":"tool_call","data":{"toolCallId":"boom","tool":42,"title":"boom","kind":"other","status":"completed"}}\n' "$boom" >> "$FREELOOP_HOME/sessions/$boom/events.jsonl"

# A session whose transcript holds a permission request no tool call was announced for, as
# the app wrote them for an external agent's file and terminal requests before 1.0.1, and
# its answer: the conversation shows it all the same (issue 105).
mkdir -p "$DATA/projects/asked"
asked=$("$APP" new "$DATA/projects/asked" -title "Check asked" -provider demo -model scripted)
seq=$(($(wc -l < "$FREELOOP_HOME/sessions/$asked/events.jsonl") + 1))
printf '{"v":1,"seq":'$seq',"ts":"2026-01-01T00:00:00Z","sid":"%s","type":"permission_requested","data":{"requestId":"perm_1_1","sessionId":"%s","toolCallId":"acp-1","tool":"shell","kind":"execute","title":"Run make deploy-asked","command":"make deploy-asked","options":[{"optionId":"allow_once","name":"Allow once","kind":"allow_once"},{"optionId":"reject_once","name":"Deny","kind":"reject_once"}],"createdAt":"2026-01-01T00:00:00Z"}}\n' "$asked" "$asked" >> "$FREELOOP_HOME/sessions/$asked/events.jsonl"
printf '{"v":1,"seq":'$((seq + 1))',"ts":"2026-01-01T00:00:01Z","sid":"%s","type":"permission_decided","data":{"requestId":"perm_1_1","toolCallId":"acp-1","outcome":"denied","actor":"user"}}\n' "$asked" >> "$FREELOOP_HOME/sessions/$asked/events.jsonl"
# And two edits an external agent asked for: a file it wrote through the app, and one whose
# change is only in its call's first report, as Gemini CLI gives it (issue 146).
seq=$((seq + 1))
while read -r kind data; do
  seq=$((seq + 1))
  printf '{"v":1,"seq":%s,"ts":"2026-01-01T00:00:02Z","sid":"%s","type":"%s","data":%s}\n' "$seq" "$asked" "$kind" "$data"
done >> "$FREELOOP_HOME/sessions/$asked/events.jsonl" <<'JSON'
permission_requested {"requestId":"perm_1_2","toolCallId":"acp-2","tool":"edit_file","kind":"edit","title":"Write written.txt","input":{"path":"/p/written.txt","old_string":"as it was\nkept\n","new_string":"as written\nkept\n"},"paths":["/p/written.txt"],"options":[]}
permission_decided {"requestId":"perm_1_2","toolCallId":"acp-2","outcome":"allowed","actor":"user"}
tool_call {"toolCallId":"g1","tool":"edit_file","title":"Edit reported.txt","kind":"edit","status":"pending","content":[{"type":"diff","path":"/p/reported.txt","oldText":"before it\n","newText":"after it\n"}]}
permission_requested {"requestId":"perm_1_3","toolCallId":"g1","tool":"edit_file","kind":"edit","title":"Edit reported.txt","input":null,"paths":["/p/reported.txt"],"options":[]}
permission_decided {"requestId":"perm_1_3","toolCallId":"g1","outcome":"allowed","actor":"user"}
tool_call_update {"toolCallId":"g1","status":"completed"}
JSON

# A session whose agent wrote a link, which a middle click or a drop loaded in the app's
# own view before 1.0.2 (issue 119). Nothing listens at its address, so a load fails the
# check by its name.
mkdir -p "$DATA/projects/link"
link=$("$APP" new "$DATA/projects/link" -title "Check link" -provider demo -model scripted)
seq=$(($(wc -l < "$FREELOOP_HOME/sessions/$link/events.jsonl") + 1))
printf '{"v":1,"seq":'$seq',"ts":"2026-01-01T00:00:00Z","sid":"%s","type":"agent_message_chunk","data":{"content":{"type":"text","text":"The notes are [here](http://127.0.0.1:9/the-agents-link-left-the-app)."}}}\n' "$link" >> "$FREELOOP_HOME/sessions/$link/events.jsonl"
restart_app "$DATA/app-boom.log"

# A project with seven finished issues, for the Board's Done column, its cap and the
# filter between projects (GUI-016); the check trusts it from its session. And two open
# ones that do not depend on each other, for a run of two issues at once (WFL-007); each
# has the demo's agent ask a question before it starts, and before its merge, so the
# check sees both wait at the same time and a merge wait.
mkdir -p "$DATA/projects/pile/backlog/issues"
git -C "$DATA/projects/pile" init -q
for n in 1 2 3 4 5 6 7; do
  printf -- '---\ntitle: Finished issue %s\nstatus: done\ntype: afk\nblockedBy: []\n---\n\n## What\nDone.\n' "$n" > "$DATA/projects/pile/backlog/issues/00$n-finished-$n.md"
done
# One carries markup that must not run, as the viewer's Markdown file does: an issue's text is
# an agent's, so it reaches the panel through the Markdown renderer.
printf '\n<img src=x onerror="window.pwned=1">\n' >> "$DATA/projects/pile/backlog/issues/001-finished-1.md"
for half in 008-left 009-right; do
  printf -- '---\ntitle: The %s half\nstatus: open\ntype: afk\nblockedBy: []\n---\n\n## What\nThe %s half, end to end.\n\nAsk which name the work file should have before starting.\n' "${half#*-}" "${half#*-}" > "$DATA/projects/pile/backlog/issues/$half.md"
done
# The run's agents and the app commit there, whatever this Mac's own git identity.
git -C "$DATA/projects/pile" config user.name check
git -C "$DATA/projects/pile" config user.email check@example.com
git -C "$DATA/projects/pile" add .
git -C "$DATA/projects/pile" -c user.name=check -c user.email=check@example.com commit -q -m "Seven finished issues"
"$APP" new "$DATA/projects/pile" -title "Check pile" -provider demo -model scripted -mode ask >/dev/null

# A project whose own command says whether its answer is right, for the project's check
# (HRN-024), and an issue whose agent writes a wrong one first (scripted.CheckMarker). The
# issue after it has the agent's account reach a limit half way, which resets seconds later
# (scripted.LimitMarker): the run waits, and goes on by itself (WFL-005).
mkdir -p "$DATA/projects/gate/backlog/issues"
git -C "$DATA/projects/gate" init -q
printf 'test:\n\t@grep -q 42 answer.txt || { echo "answer.txt does not say 42"; exit 1; }\n\t@echo "answer.txt says 42"\n' > "$DATA/projects/gate/Makefile"
printf -- '---\ntitle: The answer\nstatus: open\ntype: afk\nblockedBy: []\n---\n\n## What\nWrite the answer to answer.txt. Its first answer is wrong.\n' > "$DATA/projects/gate/backlog/issues/001-answer.md"
printf -- '---\ntitle: The rest\nstatus: open\ntype: afk\nblockedBy: [001-answer]\n---\n\n## What\nWrite the rest. Its agent reaches a limit half way.\n' > "$DATA/projects/gate/backlog/issues/002-rest.md"
git -C "$DATA/projects/gate" config user.name check
git -C "$DATA/projects/gate" config user.email check@example.com
git -C "$DATA/projects/gate" add .
git -C "$DATA/projects/gate" commit -q -m "A question with one answer"
"$APP" new "$DATA/projects/gate" -title "Check gate" -provider demo -model scripted -mode ask >/dev/null

# "Check helpers" starts two helpers (HRN-023). It is made first, the oldest: an empty
# pane offers the six sessions used last, and "Check beta" has to be among them.
for name in helpers alpha beta menu full plan workflow; do
  mkdir -p "$DATA/projects/$name"
  git -C "$DATA/projects/$name" init -q
  git -C "$DATA/projects/$name" -c user.name=check -c user.email=check@example.com commit -q --allow-empty -m start
  # The workflow's agents and the app commit there, whatever this Mac's own git identity.
  [ "$name" != workflow ] || { git -C "$DATA/projects/$name" config user.name check; git -C "$DATA/projects/$name" config user.email check@example.com; }
  # "Check full" sets a model's limit, which needs a provider in the file.
  provider=demo
  [ "$name" != full ] || provider=stand-in
  # "Check plan" starts in plan mode, for the plan's review.
  mode=ask
  [ "$name" != plan ] || mode=plan
  "$APP" new "$DATA/projects/$name" -title "Check $name" -provider "$provider" -model scripted -mode "$mode" >/dev/null
done

# Files for the viewer: Markdown carrying markup that must not run, and a PDF.
printf '# A heading\n\nSome **bold** text.\n\n<img src=x onerror="window.pwned=1">\n\n[not a link](javascript:window.pwned=1)\n\n1. One:\n\n   - in it\n     ```sh\n     make\n     ```\n2. Two\n' > "$DATA/projects/alpha/guide.md"
# One with two kinds of line ending, which the viewer does not edit (GUI-057).
printf 'one\r\ntwo\n' > "$DATA/projects/alpha/mixed.md"
# Another program at work on guide.md: once the scenario has saved it, a line is added,
# late enough that the scenario has typed on by then. It ends with the scratch folder.
(
  while [ -e "$DATA/projects/alpha/guide.md" ]; do
    if grep -q "Saved by the check" "$DATA/projects/alpha/guide.md" 2>/dev/null; then
      sleep 3
      echo "Written meanwhile." >> "$DATA/projects/alpha/guide.md"
      break
    fi
    sleep 0.3
  done
) &
# A hostile PDF: script on opening, and a link over the whole page. To the app's own address,
# since the app's policy lets localhost into a frame for the preview, so only the viewer's
# stops this one, and since it really loads, so a click that got through would show.
cat > "$DATA/projects/alpha/paper.pdf" <<PDF
%PDF-1.5
1 0 obj<</Type/Catalog/Pages 2 0 R/OpenAction<</S/JavaScript/JS(app.alert('ran'); app.launchURL('https://example.com/from-js');)>>>>endobj
2 0 obj<</Type/Pages/Kids[3 0 R]/Count 1>>endobj
3 0 obj<</Type/Page/Parent 2 0 R/MediaBox[0 0 400 300]/Contents 4 0 R/Resources<</Font<</F1 5 0 R>>>>/Annots[<</Type/Annot/Subtype/Link/Rect[0 0 400 300]/Border[0 0 0]/A<</S/URI/URI(http://localhost:$PORT/)>>>>]>>endobj
4 0 obj<</Length 40>>stream
BT /F1 20 Tf 20 150 Td (HOSTILE PDF) Tj ET
endstream endobj
5 0 obj<</Type/Font/Subtype/Type1/BaseFont/Helvetica>>endobj
trailer<</Root 1 0 R>>
PDF
printf '<html><script>window.top.pwned=1</script>' > "$DATA/projects/alpha/fake.pdf"

# A folder that is no project yet: the new-session form trusts it (issue 157).
mkdir -p "$DATA/projects/fresh"
# A session on another source than the demo provider. It never starts its agent here.
"$APP" new "$DATA/projects/beta" -title "Check agent" -profile claude-code >/dev/null

# A long transcript, to open and to follow: turns of the demo, approved from here.
mkdir -p "$DATA/projects/long"
git -C "$DATA/projects/long" init -q
long=$("$APP" new "$DATA/projects/long" -title "Check long" -provider demo -model scripted)
n=0
while [ $n -lt "${APPCHECK_TURNS:-25}" ]; do
  "$APP" prompt "$long" "go" >/dev/null 2>&1 &
  p=$!
  while kill -0 "$p" 2>/dev/null; do
    for r in $("$APP" approvals 2>/dev/null | grep -o 'perm_[0-9_]*'); do "$APP" approve "$r" >/dev/null 2>&1 || true; done
    sleep 0.05
  done
  n=$((n + 1))
done

status=0
# APPCHECK_SCENARIO runs another scenario on the same data, to try one step alone.
# headCommit is the commit this checkout is at, which the served build says it is from.
{ echo "const headCommit = \"$(git -C "$ROOT" rev-parse --short=7 HEAD 2>/dev/null || true)\";"; cat "$HERE/appcheck/lib.js" "${APPCHECK_SCENARIO:-$HERE/appcheck/scenario.js}"; } > "$DATA/fresh.js"
[ -z "${APPCHECK_SLOW:-}" ] || export APPCHECK_DEADLINE="${APPCHECK_DEADLINE:-1200}"
stage="running the desktop pass"
${APPCHECK_SLOW:+taskpolicy -c background} "$DATA/drive" "http://localhost:$PORT/" "$DATA/fresh.js" > "$OUT/results.txt" || status=$?

# A session in a window of its own (GUI-015): the same page, with the session in its address.
cat "$HERE/appcheck/lib.js" "$HERE/appcheck/window.js" > "$DATA/window.js"
APPCHECK_DEADLINE=60 ${APPCHECK_SLOW:+taskpolicy -c background} "$DATA/drive" "http://localhost:$PORT/?session=$long" "$DATA/window.js" >> "$OUT/results.txt" || status=1

# What the page says it saved has to be in the file.
if ! grep -q 'allowBypass: true' "$FREELOOP_HOME/config.yaml"; then
  echo "FAIL  bypass is in config.yaml" >> "$OUT/results.txt"
  status=1
else
  echo "ok    bypass is in config.yaml" >> "$OUT/results.txt"
fi
# The helpers' cap set in Settings reached the file (HRN-023).
if grep -q 'helpersAtOnce: 3' "$FREELOOP_HOME/config.yaml"; then
  echo "ok    the helpers' cap is in config.yaml" >> "$OUT/results.txt"
else
  echo "FAIL  the helpers' cap is in config.yaml" >> "$OUT/results.txt"
  status=1
fi
# The code's weight left Light reached the file, and the text's, put back to Regular, left it.
if grep -q 'codeWeight: 300' "$FREELOOP_HOME/config.yaml" && ! grep -q 'textWeight' "$FREELOOP_HOME/config.yaml"; then
  echo "ok    the fonts' weights are in config.yaml" >> "$OUT/results.txt"
else
  echo "FAIL  the fonts' weights are in config.yaml" >> "$OUT/results.txt"
  status=1
fi
# WFL-007: the run of two issues at once left one branch with both issues' commits, and
# of the worktrees only the run's own beside the project's checkout.
run_branch=$(git -C "$DATA/projects/pile" for-each-ref --format='%(refname:short)' 'refs/heads/freeloop/afk-run-*' | head -1)
run_log=$([ -z "$run_branch" ] || git -C "$DATA/projects/pile" log --format=%s "$run_branch")
if printf '%s\n' "$run_log" | grep -q '^008-left: done$' && printf '%s\n' "$run_log" | grep -q '^009-right: done$'; then
  echo "ok    the run of two at once has both issues' commits on its branch" >> "$OUT/results.txt"
else
  echo "FAIL  the run of two at once has both issues' commits on its branch: ${run_branch:-no branch}: $(printf '%s' "$run_log" | tr '\n' '|')" >> "$OUT/results.txt"
  status=1
fi
if [ "$(git -C "$DATA/projects/pile" worktree list | wc -l | tr -d ' ')" = 2 ] && [ "$(git -C "$DATA/projects/pile" for-each-ref 'refs/heads/freeloop/afk-00*' | wc -l | tr -d ' ')" = 2 ]; then
  echo "ok    its merged issues' worktrees are gone and their branches kept" >> "$OUT/results.txt"
else
  echo "FAIL  its merged issues' worktrees are gone and their branches kept: $(git -C "$DATA/projects/pile" worktree list | tr '\n' '|') $(git -C "$DATA/projects/pile" for-each-ref --format='%(refname:short)' refs/heads/freeloop | tr '\n' '|')" >> "$OUT/results.txt"
  status=1
fi
cat "$OUT/results.txt"

# The phone pass (GUI-052, issues 057 and 058): the phone app at an iPhone's width on a
# session of what is hard to fit on a phone, written behind the app's back, so the app
# starts again to read it. The page turns the phone server on first.
echo "-- phone"
stage="running the phone pass"
mkdir -p "$DATA/projects/phone"
git -C "$DATA/projects/phone" init -q
phone_sid=$("$APP" new "$DATA/projects/phone" -title "Check phone session" -provider demo -model scripted)
node "$HERE/appcheck/phonesession.ts" "$phone_sid" "$FREELOOP_HOME/sessions/$phone_sid/events.jsonl"
restart_app "$DATA/app-phone.log"
cat "$HERE/appcheck/lib.js" "$HERE/appcheck/phone-on.js" > "$DATA/phone-on.js"
${APPCHECK_SLOW:+taskpolicy -c background} "$DATA/drive" "http://localhost:$PORT/" "$DATA/phone-on.js" > "$OUT/results-phone.txt" || status=1
printf 'localStorage.setItem("freeloop.phone.key", "%s");\n' "$PHONE_KEY" > "$DATA/phone-init.js"
# The check's window may be covered, or never shown (CI), which WebKit reports as a
# hidden page, and a hidden phone app holds no stream open (issue 076). The phone's page
# is in front; phone.js hides it on purpose. The phone app takes the system's language
# unless one was chosen in it, and the checks read English, as the window's do.
cat >> "$DATA/phone-init.js" <<'JS'
Object.defineProperty(document, "visibilityState", { configurable: true, get: () => "visible" });
localStorage.setItem("freeloop.phone.language", "en");
JS
# The view has no authenticator: a stand-in makes and shows passkeys (OQ-052), and holds
# this phone's.
cat "$HERE/appcheck/phone-authenticator.js" >> "$DATA/phone-init.js"
printf 'localStorage.setItem("appcheck.passkeys", JSON.stringify({ "%s": %s }));\n' "$PASSKEY_ID" "$PASSKEY_JWK" >> "$DATA/phone-init.js"
cat "$HERE/appcheck/lib.js" "$HERE/appcheck/phone.js" > "$DATA/phone.js"
APPCHECK_INIT="$DATA/phone-init.js" APPCHECK_WIDTH=390 APPCHECK_HEIGHT=844 APPCHECK_DEADLINE=120 \
  ${APPCHECK_SLOW:+taskpolicy -c background} "$DATA/drive" "http://127.0.0.1:$((PORT + 1))/phone/" "$DATA/phone.js" >> "$OUT/results-phone.txt" || status=1
# The computer out of reach (issue 060): every call to it fails until the page sets
# window.__reach.
cat "$DATA/phone-init.js" > "$DATA/phone-unreachable-init.js"
cat >> "$DATA/phone-unreachable-init.js" <<'JS'
const reach = window.fetch.bind(window);
window.fetch = (input, init) => (!window.__reach && String(input instanceof Request ? input.url : input).includes("/api/") ? Promise.reject(new TypeError("Load failed")) : reach(input, init));
JS
cat "$HERE/appcheck/lib.js" "$HERE/appcheck/phone-unreachable.js" > "$DATA/phone-unreachable.js"
APPCHECK_INIT="$DATA/phone-unreachable-init.js" APPCHECK_WIDTH=390 APPCHECK_HEIGHT=844 APPCHECK_DEADLINE=60 \
  ${APPCHECK_SLOW:+taskpolicy -c background} "$DATA/drive" "http://127.0.0.1:$((PORT + 1))/phone/" "$DATA/phone-unreachable.js" >> "$OUT/results-phone.txt" || status=1
# A phone paired before passkeys (OQ-052): it is asked to add one, with the stand-in.
printf 'localStorage.setItem("freeloop.phone.key", "%s");\n' "$OLD_PHONE_KEY" > "$DATA/phone-old-init.js"
cat >> "$DATA/phone-old-init.js" <<'JS'
Object.defineProperty(document, "visibilityState", { configurable: true, get: () => "visible" });
localStorage.setItem("freeloop.phone.language", "en");
JS
cat "$HERE/appcheck/phone-authenticator.js" >> "$DATA/phone-old-init.js"
cat "$HERE/appcheck/lib.js" "$HERE/appcheck/phone-passkey.js" > "$DATA/phone-passkey.js"
APPCHECK_INIT="$DATA/phone-old-init.js" APPCHECK_WIDTH=390 APPCHECK_HEIGHT=844 APPCHECK_DEADLINE=60 \
  ${APPCHECK_SLOW:+taskpolicy -c background} "$DATA/drive" "http://127.0.0.1:$((PORT + 1))/phone/" "$DATA/phone-passkey.js" >> "$OUT/results-phone.txt" || status=1
cat "$OUT/results-phone.txt"

# The second pass: the same app on a lived-in data folder.
stage="setting up the lived-in folder"
kill "$pid" 2>/dev/null || true
wait "$pid" 2>/dev/null || true
pid=
export FREELOOP_HOME="$DATA/lived-in/home"
# The sessions are made on an empty folder, and the long transcript written into one the app
# has open would not be seen by it, so the app is stopped before the settings go in (they
# wait for the approval key, which this app keeps in memory) and starts again on all of it.
start_app "$DATA/lived-in-setup.log"
lived_in_sessions "$APP" "$DATA/lived-in"
lived_in_long_session "$APP" "$FREELOOP_HOME" "$DATA/lived-in"
kill "$pid" 2>/dev/null || true
wait "$pid" 2>/dev/null || true
pid=
# Read once by a fresh app, the long session's row learns how far its transcript goes,
# so the next start indexes it for search as it would one the app wrote itself.
start_app "$DATA/lived-in-index.log"
"$APP" events "$long_sid" -after 1000000000 >/dev/null
kill "$pid" 2>/dev/null || true
wait "$pid" 2>/dev/null || true
pid=
lived_in_files "$FREELOOP_HOME" "$DATA/agent"
start_app "$DATA/lived-in.log"
lived_in_agent_sessions "$APP" "$DATA/lived-in"
echo "-- lived-in"
stage="running the lived-in pass"
# A slow machine prints the long session's times instead of holding them to a limit.
{ if [ -n "${CI:-}${APPCHECK_SLOW:-}" ]; then echo "const slowMachine = true;"; else echo "const slowMachine = false;"; fi; cat "$HERE/appcheck/lib.js" "$HERE/appcheck/lived-in.js"; } > "$DATA/lived-in.js"
${APPCHECK_SLOW:+taskpolicy -c background} "$DATA/drive" "http://localhost:$PORT/" "$DATA/lived-in.js" > "$OUT/results-lived-in.txt" || status=1
cat "$OUT/results-lived-in.txt"

[ "$status" -eq 0 ] && echo "appcheck passed" || echo "appcheck FAILED"
exit "$status"
