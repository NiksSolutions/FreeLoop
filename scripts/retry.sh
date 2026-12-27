#!/bin/sh
# Runs a command that downloads something and, in CI, runs it again when it fails: three
# times in all, with 10 and 20 seconds between them (NFR-REL-003). A dry run in which all
# else had passed failed on 2026-12-27, most likely over one download that broke off. At
# home it runs once: whoever started it sees what is wrong and decides. Only for a command
# that may run twice.
#
#   sh scripts/retry.sh go install example.org/tool@v1.2.3
set -u
tries=1
[ -z "${CI:-}" ] || tries=3
n=1
while :; do
	"$@" && exit 0
	status=$?
	[ "$n" -lt "$tries" ] || exit "$status"
	echo "failed with status $status: $*; trying again in $((n * 10)) seconds" >&2
	sleep $((n * 10))
	n=$((n + 1))
done
