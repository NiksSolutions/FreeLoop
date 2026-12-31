#!/bin/sh
# Turns the failures in go test's output into annotations on GitHub's job (NFR-REL-003):
# the run's page lists them and GitHub's API gives them to anyone, where the job's log
# needs the repository's admin. As scripts/appcheck/annotate.sh does for the app check.
#
#   scripts/gotest-annotate.sh <file with go test's output>
#
# A step shows at most ten annotations: the failed tests, each with the first lines it
# said, or with -v the last, and what stopped a package, a panic, a time limit or a build
# that failed. Of more than ten the last one names the rest.
set -u

# A workflow command ends at its line, so a line's end in one is written %0A.
notes=$(tr -d '\r' < "$1" | awk '
  function say() {
    if (name != "" && (said > 0 || alone)) { called[++notes] = name; told[notes] = text }
    name = ""; text = ""; said = 0; alone = 0
  }
  { line = $0; gsub(/%/, "%25", line) }
  # With -v a test speaks before its result, under a line with its name.
  /^=== / { say(); test = $3; next }
  /^ *--- FAIL: / {
    say(); test = ""; sub(/^ *--- FAIL: /, "", line); name = line
    for (i = spoke[$3] - 7; i <= spoke[$3]; i++) if (i > 0) { text = text "%0A" lines[$3, i]; said++ }
    next
  }
  /^(panic: |WARNING: DATA RACE|fatal error: )/ { say(); test = ""; name = line; alone = 1; next }
  /^FAIL\t.*\[/ { say(); name = line; alone = 1; say(); next }
  /^ *--- / || /^(ok|FAIL|PASS|\?)/ { say(); test = ""; next }
  test != "" && /^[ \t]/ { sub(/^ +/, "", line); lines[test, ++spoke[test]] = substr(line, 1, 400); next }
  # What a test says is indented; what stands at the margin is the log of others.
  name != "" && said < 8 && (alone || /^[ \t]/) { sub(/^ +/, "", line); text = text "%0A" substr(line, 1, 400); said++ }
  END {
    say()
    shown = (notes > 10) ? 9 : notes
    for (i = 1; i <= shown; i++) print "::error title=Go test::" called[i] told[i]
    for (; i <= notes; i++) rest = rest (rest == "" ? "" : ", ") called[i]
    if (rest != "") print "::error title=Go test::and " (notes - shown) " more: " rest
  }
')
[ -n "$notes" ] || notes="::error title=Go test::it failed, and no test said so; the job's log says why"
printf '%s\n' "$notes"
