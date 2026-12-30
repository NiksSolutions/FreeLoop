package engine

import (
	"context"
	"errors"
	"fmt"
	"log"
	"strings"
	"time"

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
// that the app can run for it: on this computer or in the session's container, as there
// it can open a terminal before the agent has started.
func (e *Engine) canSignIn(sid string) bool {
	ses, err := e.store.GetSession(context.Background(), sid)
	if err != nil {
		return false
	}
	p, err := e.preset(ses.HarnessID)
	if err != nil || len(p.SignIn) == 0 {
		return false
	}
	envCfg, err := e.usableEnvironmentOf(ses)
	return err == nil && !isSSH(envCfg)
}

// signInEnv is where the agent of session ses signs in, and what to call when it has:
// where the agent keeps its login. That is this computer, with the environment's
// variables, or the session's container, which its sandbox is too when the agent is in it
// (ENV-012). It does not start the session's runtime, which would start the agent that is
// not signed in.
func (e *Engine) signInEnv(ctx context.Context, ses session.Session) (environment.Environment, func(), error) {
	envCfg, err := e.usableEnvironmentOf(ses)
	switch {
	case err != nil:
		return nil, nil, err
	case isSSH(envCfg):
		return nil, nil, noAgentOverSSH(envCfg)
	case !environment.IsDir(ses.WorkRoot()):
		return nil, nil, missingRoot(ses)
	case envCfg.Kind == string(environment.KindDocker):
		return e.joinContainer(ctx, ses, envCfg)
	}
	vars, err := e.resolveEnv(envCfg)
	if err != nil {
		return nil, nil, err
	}
	env, err := e.localEnv(ses.WorkRoot(), vars)
	return env, func() {}, err
}

// SignInAgent opens a terminal tab in the session that runs its agent's own
// command to sign in.
func (e *Engine) SignInAgent(ctx context.Context, sid string) (TerminalInfo, error) {
	ses, err := e.store.GetSession(ctx, sid)
	if err != nil {
		return TerminalInfo{}, err
	}
	if ses.Status == session.StatusArchived {
		return TerminalInfo{}, errors.New("unarchive the session to sign in from it")
	}
	p, err := e.runnablePreset(ses.HarnessID)
	if err != nil {
		return TerminalInfo{}, err
	}
	if len(p.SignIn) == 0 {
		return TerminalInfo{}, fmt.Errorf("%s has no command of its own to sign in with; %s", p.Name, p.Notes)
	}
	return e.openIn(ctx, sid,
		func(ctx context.Context, _ string) (environment.Environment, func(), error) {
			env, done, err := e.signInEnv(ctx, ses)
			if err != nil {
				return nil, nil, err
			}
			ended, err := e.npxSignIn(ctx, p, env)
			if err != nil {
				done()
				return nil, nil, err
			}
			return env, func() {
				ended()
				if d, ok := env.(*environment.Docker); ok {
					ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
					defer cancel()
					if err := d.KeepLogin(ctx, true); err != nil {
						log.Printf("session %s: %v", sid, err)
					}
				}
				done()
			}, nil
		},
		func(env environment.Environment) (environment.TerminalSpec, error) { return e.signInSpec(p, env) })
}

// signInSpec is the terminal that runs preset p's command to sign in, in env.
func (e *Engine) signInSpec(p config.HarnessPreset, env environment.Environment) (environment.TerminalSpec, error) {
	argv := p.SignIn
	_, local := env.(*environment.Local)
	if !local && len(p.SignInContainer) > 0 {
		argv = p.SignInContainer
	}
	// A box has the agent in its image, and no way to download another program.
	d, _ := env.(*environment.Docker)
	boxed := environment.Boxed(env) && p.Sandbox != nil && len(p.Sandbox.SignIn) > 0
	if boxed {
		argv = append([]string{d.Agent()}, p.Sandbox.SignIn...)
	}
	words := make([]string, len(argv))
	for i, w := range argv {
		words[i] = shellQuote(w)
	}
	command := strings.Join(words, " ")
	if !local && (boxed || usesNode(argv[0])) {
		command = inEmptyFolder + downloadLine(argv) + command
	}
	// After the login shell's startup files, which may put another Node.js first.
	if first := e.agentPath(p, env); first != "" {
		command = environment.PathFirst(first) + command
	}
	spec, err := environment.LoginCommand(env, command)
	if err != nil {
		return spec, err
	}
	// Not from the project, as in a container: a repository's node_modules or .npmrc would
	// choose what npx runs, outside the sandbox.
	if local && usesNode(argv[0]) {
		if spec.Cwd, err = e.agentStart(p); err != nil {
			return spec, err
		}
	}
	spec.Cols, spec.Rows = 100, 30
	return spec, nil
}
