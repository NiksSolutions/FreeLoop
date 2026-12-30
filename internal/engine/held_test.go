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

// GUI-058: the mark says only what is so. The system's sandbox holds the commands the app
// runs. An agent that runs its own, and every agent on a system without a sandbox, is in a
// container (ENV-012), but for one whose session is from before that.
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
		env, harness      string
		confiner, outside bool
		want              string
		box               bool
	}{
		{"local", builtin.ID, true, false, "", false},
		{"local", config.ClaudeCodePresetID, true, false, "", false},
		{"off", builtin.ID, true, false, "", false},
		{"off", config.ClaudeCodePresetID, true, false, "", false},
		{"sandboxed", builtin.ID, true, false, HeldSandbox, false},
		{"sandboxed", config.ClaudeCodePresetID, true, false, HeldSandbox, true},
		{"sandboxed", config.ClaudeCodePresetID, true, true, HeldOutside, false},
		{"sandboxed", builtin.ID, false, false, HeldSandbox, true},
		{"sandboxed", config.ClaudeCodePresetID, false, false, HeldSandbox, true},
		{"docker", builtin.ID, true, false, HeldContainer, false},
		{"docker", config.ClaudeCodePresetID, false, false, HeldContainer, false},
		{"ssh", builtin.ID, true, false, HeldRemote, false},
	} {
		e.confiner = nil
		if c.confiner {
			e.confiner = anyConfiner{}
		}
		env := e.boxed(envs[c.env], c.harness, c.outside)
		if got := e.heldBy(env, c.harness); got != c.want || env.Boxed != c.box {
			t.Errorf("%s in %s, a sandbox %v, outside %v: held by %q, in a container %v", c.harness, c.env, c.confiner, c.outside, got, env.Boxed)
		}
	}
	for _, h := range e.ListHarnesses() {
		if h.OwnCommands != (h.ID != builtin.ID) {
			t.Errorf("%s: OwnCommands = %v", h.ID, h.OwnCommands)
		}
	}
}
