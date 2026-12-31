#!/bin/sh
# HRN-007: runs the HRN-005 scenario with each built-in preset's real agent, at
# the version it pins, on a local stand-in for its model, and checks how each says which
# MCP tool it calls, which deny rules go by (SEC-002), that goose's own tools keep to the
# rules, that goose asks for the agents it runs as its provider, that nothing a repository
# brings for an agent runs before the project is trusted (SEC-006), and that what an agent's
# own settings allow is asked about here all the same (SEC-015), that the user's deny rules
# hold for what Claude Code does without asking (SEC-002), that the subagents Claude Code
# and Codex start by themselves have sessions here (HRN-025), and that the two say what they
# go on with after a turn (NFR-PERF-004). Needs no key and sends no prompt to a vendor; it
# downloads the agents (about 900 MB) into a folder of their own and gives each run a scratch
# home, so no login of yours is read.
# Rerun it after changing a pinned version in internal/config/presets.go.
set -eu
cd "$(dirname "$0")/.."
dir="${FREELOOP_AGENTS_DIR:-${TMPDIR:-/tmp}/freeloop-agents}"
goose_version="1.57.0"

pinned() { # the npm package@version a preset names; its signIn may name it again
	spec="$(grep -oE "\"$1@[0-9][^\"]*\"" internal/config/presets.go | tr -d '"' | sort -u)"
	if [ "$(printf '%s\n' "$spec" | grep -c .)" -ne 1 ]; then
		echo "internal/config/presets.go pins $1 $(printf '%s' "$spec" | tr '\n' ' '); it must name one version" >&2
		exit 1
	fi
	echo "$spec"
}
npm_agent() { # folder, package
	spec="$(pinned "$2")"
	mkdir -p "$dir/$1"
	(cd "$dir/$1" && npm install --silent --no-audit --no-fund --ignore-scripts "$spec")
}
npm_agent claude @agentclientprotocol/claude-agent-acp
npm_agent gemini @google/gemini-cli
npm_agent codex @agentclientprotocol/codex-acp
npm_agent opencode opencode-ai
npm_agent copilot @github/copilot
if [ ! -x "$dir/goose/goose" ] || ! "$dir/goose/goose" --version | grep -q "$goose_version"; then
	mkdir -p "$dir/goose"
	curl -fsSL --retry 3 --retry-all-errors -o "$dir/goose/goose.tar.bz2" "https://github.com/block/goose/releases/download/v$goose_version/goose-$(uname -m | sed s/arm64/aarch64/)-apple-darwin.tar.bz2"
	# Pinned by hash in scripts/agents.sha256; this program is about to run. A new
	# version or platform is added on purpose, by running once with TRUST_NEW_AGENT=1.
	sum=$(shasum -a 256 "$dir/goose/goose.tar.bz2" | cut -d' ' -f1)
	entry="goose $goose_version $(uname -m)"
	pinned=$(grep "^$entry " scripts/agents.sha256 2>/dev/null | cut -d' ' -f4)
	if [ "$sum" != "$pinned" ]; then
		if [ -z "$pinned" ] && [ -n "${TRUST_NEW_AGENT:-}" ]; then
			echo "$entry $sum" >> scripts/agents.sha256
			echo "pinned $entry $sum; commit scripts/agents.sha256"
		elif [ -z "$pinned" ]; then
			# Not pinned for this Mac yet: Goose is left out, and the test says so,
			# rather than running a program nobody has checked.
			echo "goose $goose_version is not pinned for $(uname -m): its scenarios are skipped; see scripts/verify-agents.sh" >&2
			rm -f "$dir/goose/goose.tar.bz2"
		else
			echo "goose $goose_version has checksum $sum, expected $pinned; see scripts/verify-agents.sh" >&2
			rm -f "$dir/goose/goose.tar.bz2"
			exit 1
		fi
	fi
	[ ! -f "$dir/goose/goose.tar.bz2" ] || tar xjf "$dir/goose/goose.tar.bz2" -C "$dir/goose"
fi
# The tests' own exit status is the script's: piped straight into grep, a failing agent
# left it 0, and CI's weekly run green (found 2026-11-22, when goose first ran).
out="$(mktemp)"
status=0
FREELOOP_AGENTS_DIR="$dir" go test ./internal/harness/acp/ -count=1 -v -run '^(TestPresetScenarios|TestPresetsNameTheirMCPTools|TestGooseKeepsToTheRules|TestGooseOnAnotherAgent|TestGooseDoesNotStartOnAnAgentThatAsksNobody|TestAgentsRunNothingOfAnUntrustedProject|TestClaudeCodeTakesNothingOfAnUntrustedProject|TestClaudeCodeHoldsAgainstAHostileRepository|TestAnAgentsOwnSettingsAllowNothing|TestWhatClaudeCodesOwnSettingsForbidHolds|TestDenyRulesHoldForWhatClaudeCodeDoesUnasked|TestARefusalByThePluginsHookHoldsInAutoMode|TestAgentsReportTheirSubagents|TestAgentsSayWhatTheyGoOnWith|TestClaudeCodeGoesOnByItself)$' -timeout 30m > "$out" 2>&1 || status=$?
grep -E '^ *(---|ok|FAIL|PASS)|_test.go:[0-9]+: (allowed|denied|plan mode|the conversation|usage|MCP tool|goose.s rules|goose on [a-z-]+,|a project.s (programs|settings)|own settings|deny rules)' "$out" || true
[ "$status" -eq 0 ] || grep -E '_test.go:[0-9]+:' "$out" | grep -v -E ': (allow|deny|plan): model ' || true
[ "$status" -eq 0 ] || [ -z "${GITHUB_ACTIONS:-}" ] || scripts/gotest-annotate.sh "$out"
rm -f "$out"
exit "$status"
