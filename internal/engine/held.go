package engine

import (
	"cmp"
	"context"
	"slices"

	"github.com/FinanceNik/Freeloop/internal/config"
	"github.com/FinanceNik/Freeloop/internal/environment"
	"github.com/FinanceNik/Freeloop/internal/harness/builtin"
	"github.com/FinanceNik/Freeloop/internal/session"
)

// What holds a session (GUI-058): the mark the app shows on it, so that one in the
// sandbox is told from one on the open computer. It says only what is so. The sandbox
// holds the commands Freeloop runs, and an external agent runs its own (ENV-009), so its
// session in a sandboxed environment is told apart too, as one the sandbox does not hold.
const (
	// HeldSandbox: its commands run in the sandbox.
	HeldSandbox = "sandbox"
	// HeldOutside: its environment has a sandbox, and its agent runs its commands outside it.
	HeldOutside = "outside"
	// HeldContainer: its agent and commands run in a container (ENV-005).
	HeldContainer = "container"
	// HeldRemote: its commands run on another machine (ENV-008).
	HeldRemote = "remote"
)

// runsOwnCommands reports an agent that runs its commands itself, out of the sandbox's
// reach, rather than through the app.
func runsOwnCommands(harnessID string) bool { return harnessID != builtin.ID }

// heldBy is what holds a session of harnessID's in c, or "" for nothing. A sandbox this
// system does not have holds nothing: such a session does not start.
func (e *Engine) heldBy(c config.Environment, harnessID string) string {
	switch {
	case c.Kind == string(environment.KindDocker):
		return HeldContainer
	case isSSH(c):
		return HeldRemote
	case !e.confines(c):
		return ""
	case runsOwnCommands(harnessID):
		return HeldOutside
	}
	return HeldSandbox
}

// SessionHold is what holds a session, in full, for what its mark opens.
type SessionHold struct {
	By          string `json:"by"`
	Environment string `json:"environment"`
	// Network, Hosts and Write are the sandbox's: localhost, none or hosts with the
	// hosts, and the folders its commands write in besides the session's.
	Network string   `json:"network"`
	Hosts   []string `json:"hosts"`
	Write   []string `json:"write"`
	// Host is the machine of an SSH environment.
	Host string `json:"host"`
	// Changed is set while the session runs with the environment as it was before an
	// edit, which it takes up when it starts again.
	Changed bool `json:"changed"`
}

// holds is the environment session ses runs with: as it was when a running session
// started, since an edit does not reach that one, and as it is now for any other.
func (e *Engine) holds(ses session.Session) (c config.Environment, changed bool, err error) {
	now, err := e.environment(cmp.Or(ses.EnvironmentID, DefaultEnvironmentID))
	e.mu.Lock()
	r := e.runtimes[ses.ID]
	e.mu.Unlock()
	if r == nil || r.envCfg.ID == "" {
		return now, false, err
	}
	return r.envCfg, err != nil || now.Fingerprint() != r.envCfg.Fingerprint(), nil
}

// SessionHold says what holds session sid.
func (e *Engine) SessionHold(ctx context.Context, sid string) (SessionHold, error) {
	ses, err := e.store.GetSession(ctx, sid)
	if err != nil {
		return SessionHold{}, err
	}
	c, changed, err := e.holds(ses)
	if err != nil {
		return SessionHold{}, err
	}
	out := SessionHold{By: e.heldBy(c, ses.HarnessID), Environment: c.Name, Hosts: []string{}, Write: []string{}, Host: c.Host, Changed: changed}
	if c.SandboxOn() {
		out.Network = cmp.Or(c.Sandbox.Network, string(environment.NetworkLocalhost))
		out.Hosts = append(out.Hosts, c.Sandbox.Hosts...)
		out.Write = append(out.Write, c.Sandbox.Write...)
	}
	return out, nil
}

// withHeld says of each session in list what holds it.
func (e *Engine) withHeld(list []session.Session) []session.Session {
	list = slices.Clone(list)
	for i := range list {
		if c, _, err := e.holds(list[i]); err == nil {
			list[i].HeldBy = e.heldBy(c, list[i].HarnessID)
		}
	}
	return list
}
