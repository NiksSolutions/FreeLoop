#!/bin/sh
# Turns what a failed app check printed into annotations on GitHub's job (NFR-REL-003):
# the run's page lists them, and GitHub's API gives them to anyone, where the job's log
# and its artifact need the repository's admin. So a failed run says which checks failed
# without a sign-in, and scripts/appcheck-failures.ts can count them across runs.
#
#   scripts/appcheck/annotate.sh <folder with results*.txt> [what the check was doing]
#
# A step shows at most ten annotations, so ten are sent: the failed checks of each pass
# (results.txt the desktop, results-phone.txt the phone, results-lived-in.txt the lived-in
# folder, results-start.txt the app that did not start), or, when the check stopped before
# any failed, what it was doing then.
set -u

out=$1
stage=${2:-}
# In the order the passes run.
notes=$(for f in "$out/results-start.txt" "$out/results.txt" "$out/results-phone.txt" "$out/results-lived-in.txt"; do
  [ -f "$f" ] || continue
  pass=${f##*/results}
  pass=${pass%.txt}
  pass=${pass#-}
  # A workflow command ends at its line, and % starts an escape in it.
  grep -e '^FAIL' -e 'took too long' -e 'did not run' -e 'did not load' -e 'did not start' "$f" |
    sed -e 's/%/%25/g' -e "s/^/::error title=App check${pass:+ ($pass)}::/"
done)
[ -n "$notes" ] || notes="::error title=App check::it stopped${stage:+ while $stage}, before any check failed; the job's log says why"
printf '%s\n' "$notes" | head -10
