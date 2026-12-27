package acp

import (
	"cmp"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/FinanceNik/Freeloop/internal/environment"
)

// An agent on the Claude Agent SDK is told that the app's rules alone decide (SEC-015,
// OQ-073). By itself it asks only about what its own settings leave open, so an allow rule
// the user once clicked in its terminal, a trusted project's, or a skill's allowed-tools got
// past every deny rule here (issue 182). It is told as an administrator would tell it: with
// managed settings, of which only the rules count. That leaves out the rules by which its
// settings deny a call or have it ask about one, too, so the app reads those where the agent
// does and passes them on: what the user forbade the agent holds here as well.

// ownRules are what the agent's own settings deny, and what they have it ask about.
type ownRules struct {
	Deny []string `json:"deny,omitempty"`
	Ask  []string `json:"ask,omitempty"`
}

// managed are the settings the agent is given as an administrator's. A command in its own
// sandbox is asked about as any other.
func (r ownRules) managed() map[string]any {
	m := map[string]any{"allowManagedPermissionRulesOnly": true, "sandbox": map[string]any{"autoAllowBashIfSandboxed": false}}
	if len(r.Deny)+len(r.Ask) > 0 {
		m["permissions"] = r
	}
	return m
}

// printSettings prints the settings files whose rules Claude Code goes by in the folder it
// runs in, as it was seen to read them: the user's, and with $4 set the project's, the local
// ones beside them, and the local ones at the top of the repository, for a linked worktree of
// the main checkout. Each is its name, the folder a path in its rules starts from when that is
// not the project's, and its text, with the mark in $1 before each of the three and after the
// last file: the login shell this runs through, as the agent does, may print something of its
// own. $2 and $3 are the preset's CLAUDE_CONFIG_DIR and HOME, which that shell may have set to
// something else. In Git Bash, pwd -W is the folder as Windows names it.
const printSettings = `mark=$1
show() { if [ -e "$2" ]; then printf %s "$mark$2$mark$1$mark"; cat "$2" || exit 1; fi; }
own=$(cd "${2:-${CLAUDE_CONFIG_DIR:-${3:-$HOME}/.claude}}" >/dev/null 2>&1 && { (pwd -W) 2>/dev/null || pwd; })
if [ -n "$own" ]; then show "$own" "$own/settings.json"; fi
if [ -n "$4" ]; then
show "" .claude/settings.json
show "" .claude/settings.local.json
for top in "$(git rev-parse --show-toplevel 2>/dev/null)" "$(git rev-parse --path-format=absolute --git-common-dir 2>/dev/null)"; do
top=${top%/.git}
if [ -n "$top" ]; then show "" "$top/.claude/settings.local.json"; fi
done
fi
printf %s "$mark"`

// maxOwnSettings bounds what is read of the agent's settings.
const maxOwnSettings = 4 << 20

// readOwnRules starts reading those rules, where and as the agent does, while the agent
// itself starts; what it returns waits for them. A settings file that is there and cannot be
// read is an error, so that no denial is lost in silence.
func (s *session) readOwnRules(ctx context.Context) func() error {
	if !s.preset.TakesRules() {
		return func() error { return nil }
	}
	done := make(chan error, 1)
	go func() {
		var err error
		s.own, err = s.findOwnRules(ctx)
		done <- err
	}()
	return func() error {
		if err := <-done; err != nil {
			return fmt.Errorf("%s was not started: Freeloop could not read what its own settings forbid it, which then would not hold here (%w)", s.preset.Name, err)
		}
		return nil
	}
}

func (s *session) findOwnRules(ctx context.Context) (all ownRules, err error) {
	random := make([]byte, 16)
	rand.Read(random)
	mark, trusted := hex.EncodeToString(random), ""
	if s.p.Trusted != nil && s.p.Trusted() {
		trusted = "yes"
	}
	res, err := s.env.Exec(ctx, environment.ExecSpec{
		Argv:       []string{"sh", "-c", printSettings, "sh", mark, s.preset.Env["CLAUDE_CONFIG_DIR"], s.preset.Env["HOME"], trusted},
		LoginShell: true, SeparateStderr: true, MaxOutput: maxOwnSettings, Timeout: StartTimeout,
		// The agent, which no sandbox of the app's holds either, reads the same files.
		OutsideSandbox: true,
	})
	if err != nil {
		return all, err
	}
	// Three parts for each file, and what comes after the last mark, which is there only when
	// everything was printed.
	parts := strings.Split(res.Output, mark)[1:]
	if n := len(parts); n%3 != 1 || res.Truncated {
		why := cmp.Or(tellingLine(res.Stderr), fmt.Sprintf("the shell ended with status %d", res.ExitCode))
		switch {
		case res.Truncated:
			why = fmt.Sprintf("they are over %d MB", maxOwnSettings>>20)
		case res.TimedOut:
			why = "it took too long"
		case n >= 3:
			why = parts[n-3] + ": " + why
		}
		return all, fmt.Errorf("%s", why)
	}
	for file := range slices.Chunk(parts[:len(parts)-1], 3) {
		own, err := rulesOf(file[2])
		if err != nil {
			return all, fmt.Errorf("%s: %w", file[0], err)
		}
		all.Deny = withRules(all.Deny, own.Deny, file[1])
		all.Ask = withRules(all.Ask, own.Ask, file[1])
	}
	return all, nil
}

// rulesOf takes the deny and ask rules out of a settings file as the agent does: by a name's
// exact spelling, the last of one that is there twice, and what is text of a list's entries.
func rulesOf(text string) (own ownRules, err error) {
	text = strings.TrimPrefix(text, "\ufeff")
	if strings.TrimSpace(text) == "" {
		return own, nil
	}
	var settings, rules map[string]json.RawMessage
	take := func(from map[string]json.RawMessage, name string, to any) {
		if raw := from[name]; raw != nil && err == nil {
			if err = json.Unmarshal(raw, to); err != nil {
				err = fmt.Errorf("%s: %w", name, err)
			}
		}
	}
	err = json.Unmarshal([]byte(text), &settings)
	take(settings, "permissions", &rules)
	for name, to := range map[string]*[]string{"deny": &own.Deny, "ask": &own.Ask} {
		var list []any
		take(rules, name, &list)
		for _, entry := range list {
			if rule, ok := entry.(string); ok {
				*to = append(*to, rule)
			}
		}
	}
	return own, err
}

// withRules are rules and those of a settings file in folder, each once.
func withRules(rules, more []string, folder string) []string {
	for _, r := range more {
		if r = fromFolder(r, folder); !slices.Contains(rules, r) {
			rules = append(rules, r)
		}
	}
	return rules
}

// fileTools are the tools whose rules name files. A path in one that starts with a slash
// starts from the settings' own folder, and with two from the top of the disk.
var fileTools = []string{"Read", "Edit", "Write", "MultiEdit", "NotebookEdit", "NotebookRead", "Glob", "Grep", "LS"}

// fromFolder spells a rule of a settings file in folder so that it means the same passed on,
// where a path that starts with a slash starts from the project; folder is "" for the project's.
func fromFolder(rule, folder string) string {
	tool, path, ok := strings.Cut(rule, "(/")
	if !ok || folder == "" || strings.HasPrefix(path, "/") || !slices.Contains(fileTools, tool) {
		return rule
	}
	if len(folder) > 1 && folder[1] == ':' {
		folder = "/" + strings.ToLower(folder[:1]) + folder[2:] // C:/Users/me is /c/Users/me in a rule
	}
	return tool + "(/" + folder + "/" + path
}
