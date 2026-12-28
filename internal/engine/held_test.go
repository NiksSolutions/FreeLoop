package engine

import (
	"testing"

	"github.com/FinanceNik/Freeloop/internal/config"
	"github.com/FinanceNik/Freeloop/internal/environment"
	"github.com/FinanceNik/Freeloop/internal/harness/builtin"
)

type anyConfiner struct{}

func (anyConfiner) Confine(_ environment.Confinement, argv []string) ([]string, error) {
	return argv, nil
}

// GUI-058: the mark says only what is so. The sandbox holds the commands the app runs, not
// those of an agent that runs its own, and nothing on a system that has none.
func TestHeldBy(t *testing.T) {
	t.Parallel()
	e := openTest(t, t.TempDir())
	defer e.Close()
	off := sandboxedEnvironment()
	off.Sandbox = &config.Sandbox{}
	envs := map[string]config.Environment{
		"local": defaultEnvironment(), "sandboxed": sandboxedEnvironment(), "off": off,
		"docker": {ID: "d", Kind: "docker", Image: "alpine"}, "ssh": {ID: "s", Kind: "ssh", Host: "box"},
	}
	for _, c := range []struct {
		env, harness string
		confiner     bool
		want         string
	}{
		{"local", builtin.ID, true, ""},
		{"local", config.ClaudeCodePresetID, true, ""},
		{"off", builtin.ID, true, ""},
		{"sandboxed", builtin.ID, true, HeldSandbox},
		{"sandboxed", config.ClaudeCodePresetID, true, HeldOutside},
		{"sandboxed", builtin.ID, false, ""},
		{"docker", builtin.ID, true, HeldContainer},
		{"docker", config.ClaudeCodePresetID, false, HeldContainer},
		{"ssh", builtin.ID, true, HeldRemote},
	} {
		e.confiner = nil
		if c.confiner {
			e.confiner = anyConfiner{}
		}
		if got := e.heldBy(envs[c.env], c.harness); got != c.want {
			t.Errorf("%s in %s, a sandbox %v: held by %q, want %q", c.harness, c.env, c.confiner, got, c.want)
		}
	}
	for _, h := range e.ListHarnesses() {
		if h.OwnCommands != (h.ID != builtin.ID) {
			t.Errorf("%s: OwnCommands = %v", h.ID, h.OwnCommands)
		}
	}
}
