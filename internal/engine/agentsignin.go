package engine

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/FinanceNik/Freeloop/internal/config"
	"github.com/FinanceNik/Freeloop/internal/environment"
	"github.com/FinanceNik/Freeloop/internal/session"
)

// Signing an agent in from its session (HRN-022). An agent that says it is not
// signed in gets a Sign in button, which opens a terminal tab running the agent's
// own command to sign in (HarnessPreset.SignIn), on the Node.js the agent runs on.
// The agent signs in by itself: what it asks for and what it keeps are its own, in
// its own files, and the app passes nothing on (HRN-008).

// canSignIn reports a session whose agent has a command of its own to sign in with
// that the app can run for it: on this computer, as only there can it open the
// agent's terminal before the agent has started.
func (e *Engine) canSignIn(sid string) bool {
	ses, err := e.store.GetSession(context.Background(), sid)
	if err != nil {
		return false
	}
	p, err := e.preset(ses.HarnessID)
	if err != nil || len(p.SignIn) == 0 {
		return false
	}
	envCfg, err := e.usableEnvironment(cmp.Or(ses.EnvironmentID, DefaultEnvironmentID))
	return err == nil && envCfg.Kind != string(environment.KindDocker) && !isSSH(envCfg)
}

// signInEnv is where the agent of session ses signs in: its folder on this
// computer, with its environment's variables, outside the sandbox, since the agent
// keeps its login in the user's home folder. It does not start the session's
// runtime, which would start the agent that is not signed in.
func (e *Engine) signInEnv(ses session.Session) (*environment.Local, config.HarnessPreset, error) {
	p, err := e.runnablePreset(ses.HarnessID)
	if err != nil {
		return nil, p, err
	}
	if len(p.SignIn) == 0 {
		return nil, p, fmt.Errorf("%s has no command of its own to sign in with; %s", p.Name, p.Notes)
	}
	envCfg, err := e.usableEnvironment(cmp.Or(ses.EnvironmentID, DefaultEnvironmentID))
	if err != nil {
		return nil, p, err
	}
	if envCfg.Kind == string(environment.KindDocker) || isSSH(envCfg) {
		return nil, p, fmt.Errorf("%s runs in the %s environment and signs in there; run %s in a terminal in it", p.Name, envCfg.Name, strings.Join(p.SignIn, " "))
	}
	if !environment.IsDir(ses.WorkRoot()) {
		return nil, p, missingRoot(ses)
	}
	vars, err := e.resolveEnv(envCfg)
	if err != nil {
		return nil, p, err
	}
	env, err := e.localEnv(ses.WorkRoot(), vars)
	return env, p, err
}

// SignInAgent opens a terminal tab in the session that runs its agent's own
// command to sign in.
func (e *Engine) SignInAgent(ctx context.Context, sid string) (TerminalInfo, error) {
	if err := e.terminalRoom(ctx, sid); err != nil {
		return TerminalInfo{}, err
	}
	ses, err := e.store.GetSession(ctx, sid)
	if err != nil {
		return TerminalInfo{}, err
	}
	if ses.Status == session.StatusArchived {
		return TerminalInfo{}, errors.New("unarchive the session to sign in from it")
	}
	env, p, err := e.signInEnv(ses)
	if err != nil {
		return TerminalInfo{}, err
	}
	words := make([]string, len(p.SignIn))
	for i, w := range p.SignIn {
		words[i] = shellQuote(w)
	}
	command := strings.Join(words, " ")
	// After the login shell's startup files, which may put another Node.js first.
	if first := e.agentPath(p, env); first != "" {
		command = environment.PathFirst(first) + command
	}
	spec, err := environment.LoginCommand(env, command)
	if err != nil {
		return TerminalInfo{}, err
	}
	// Not from the project: a repository's node_modules or .npmrc would choose what npx
	// runs, outside the sandbox.
	if usesNode(p.SignIn[0]) {
		if spec.Cwd, err = e.agentStart(p); err != nil {
			return TerminalInfo{}, err
		}
	}
	spec.Cols, spec.Rows = 100, 30
	return e.startTerminal(ctx, sid, env, spec)
}
