# The lived-in data folder for the app check's second pass (sourced by appcheck.sh):
# settings as a user has them after weeks, not a fresh install's. What the app
# itself must add, a global allow rule, the scenario adds through the page.

# lived_in_files writes the files the app reads at start into the data folder $1. $2 is the
# program of an agent of the user's own.
lived_in_files() {
  home=$1
  mkdir -p "$home/presets/harnesses"
  # The agent the tests of the agent client use, which does what a message spells out and
  # starts subagents by itself (HRN-025).
  cat > "$home/presets/harnesses/own-agent.yaml" <<YAML
name: Own agent
command: $2
env:
  FREELOOP_ACP_TEST_AGENT: "1"
YAML
  # The same one, asked as Claude Code is to say whether it works (HRN-026).
  cat > "$home/presets/harnesses/going-on.yaml" <<YAML
name: Agent that goes on
command: $2
skills: claude-plugin
env:
  FREELOOP_ACP_TEST_AGENT: "1"
YAML
  # And as one that is not signed in until its own command has run (HRN-022).
  cat > "$home/presets/harnesses/signs-in.yaml" <<YAML
name: Agent that signs in
command: $2
signIn: [touch, $2-login]
env:
  FREELOOP_ACP_TEST_AGENT: "1"
  FREELOOP_ACP_TEST_AUTH: $2-login
YAML
  # A default profile on an external agent, a default token optimizer (waiting for
  # its approval, as one chosen in a file does), a larger font, a hook written by hand.
  # And Nord chosen under an older version of the app, which held fewer of its colours
  # and recorded no fingerprint: the app should take the rest of Nord up (GUI-053).
  cat > "$home/config.yaml" <<'YAML'
ui:
  onboarded: true
  theme: dark
  language: en
  fontSize: 15
  style: nord
defaults:
  profileId: opencode
  optimizer: rtk
hooks:
  - event: pre_tool_use
    match: shell
    command: "true"
YAML
  cat > "$home/colors.json" <<'JSON'
{"version": 1, "light": {"accent": "#4c6d97"}, "dark": {"accent": "#88c0d0"}}
JSON
  # And a llama.cpp server, whose logo its makers let other apps show (GUI-034), on a
  # port where nothing listens: the check only draws its mark.
  cat > "$home/providers.yaml" <<'YAML'
version: 1
providers:
  - id: stand-in
    name: Stand-in
    type: scripted
  - id: llama
    name: llama.cpp server
    type: openai_compat
    preset: llamacpp
    baseUrl: http://127.0.0.1:9/v1
YAML
  # A server that cannot start.
  cat > "$home/mcp.yaml" <<'YAML'
version: 1
servers:
  - id: broken
    name: Broken server
    transport: stdio
    command: /nonexistent/mcp-server
YAML
  # Dozens of skills with long descriptions, as a Claude Code user's are.
  n=1
  while [ $n -le 40 ]; do
    d="$home/skills/skill-$n"
    mkdir -p "$d"
    cat > "$d/SKILL.md" <<MD
---
name: skill-$n
description: Use this skill whenever you are about to review, design, data, chart, plot, settings, session or anything else that needs careful step $n of a long and thorough process with many words in it, so that a search finds letters everywhere.
---

Do step $n.
MD
    n=$((n + 1))
  done
}

# lived_in_sessions makes sessions in six projects under $2 with the app $1.
lived_in_sessions() {
  app=$1
  data=$2
  i=1
  for p in api web docs infra mobile data; do
    mkdir -p "$data/projects/$p"
    git -C "$data/projects/$p" init -q
    git -C "$data/projects/$p" -c user.name=check -c user.email=check@example.com commit -q --allow-empty -m start
    k=1
    while [ $k -le 5 ]; do
      # The default profile is on an agent that may not be here, so these name theirs.
      "$app" new "$data/projects/$p" -title "Work $i" -profile default -provider demo -model scripted >/dev/null
      i=$((i + 1))
      k=$((k + 1))
    done
  done
}

# lived_in_agent_sessions makes a session on each of the user's own agents, which the app takes
# once it started with their files, in a project under $2 with the app $1. The subagents of the
# first edit notes.txt.
lived_in_agent_sessions() {
  mkdir -p "$2/projects/shop"
  printf 'hello\n' > "$2/projects/shop/notes.txt"
  "$1" new "$2/projects/shop" -title "Own subagents" -profile own-agent -mode ask >/dev/null
  "$1" new "$2/projects/shop" -title "Goes on by itself" -profile going-on -mode ask >/dev/null
  "$1" new "$2/projects/shop" -title "Signs in later" -profile signs-in -mode ask >/dev/null
  "$1" new "$2/projects/shop" -title "Signs in too" -profile signs-in -mode ask >/dev/null
}

# lived_in_long_session makes the made-up long session (80,000 events, issue 040) in
# the project "api" under $3, with the app $1 and the data folder's home $2: the
# session is made by the app, then its transcript is replaced by the generated one (the
# caller restarts the app after: it holds the old file's seqs and offsets until it does).
# The generator is frontend/src/longfixture.ts.
lived_in_long_session() {
  app=$1
  home=$2
  sid=$("$app" new "$3/projects/api" -title "Long session" -profile default -provider demo -model scripted)
  node "$ROOT/scripts/appcheck/longsession.ts" "${LONG_SHAPE:-tools}" "$sid" "$home/sessions/$sid/events.jsonl"
  long_sid=$sid
}
