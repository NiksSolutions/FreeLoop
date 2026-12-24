#!/bin/sh
# Turns the failures in go test's output into annotations on GitHub's job (NFR-REL-003):
# the run's page lists them and GitHub's API gives them to anyone, where the job's log
# needs the repository's admin. As scripts/appcheck/annotate.sh does for the app check.
#
#   scripts/gotest-annotate.sh <file with go test's output>
#
# A step shows at most ten annotations: the failed tests, each with the first lines it
# said, and what stopped a package, a panic, a time limit or a build that failed.
set -u

# A workflow command ends at its line, so a line's end in one is written %0A.
notes=$(tr -d '\r' < "$1" | awk '
  function say() { if (name != "" && (said > 0 || alone)) print "::error title=Go test::" name text; name = ""; text = ""; said = 0; alone = 0 }
  { line = $0; gsub(/%/, "%25", line) }
  /^ *--- FAIL: / { say(); sub(/^ *--- FAIL: /, "", line); name = line; next }
  /^(panic: |WARNING: DATA RACE|fatal error: )/ { say(); name = line; alone = 1; next }
  /^FAIL\t.*\[/ { say(); name = line; alone = 1; say(); next }
  /^ *(---|===) / || /^(ok|FAIL|PASS|\?)/ { say(); next }
  # What a test says is indented; what stands at the margin is the log of others.
  name != "" && said < 8 && (alone || /^[ \t]/) { sub(/^ +/, "", line); text = text "%0A" substr(line, 1, 400); said++ }
  END { say() }
')
[ -n "$notes" ] || notes="::error title=Go test::it failed, and no test said so; the job's log says why"
printf '%s\n' "$notes" | head -10
