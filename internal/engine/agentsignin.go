package engine

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"strings"
	"time"

	"github.com/FinanceNik/Freeloop/internal/config"
	"github.com/FinanceNik/Freeloop/internal/environment"
	"github.com/FinanceNik/Freeloop/internal/event"
	"github.com/FinanceNik/Freeloop/internal/session"
)

// Signing an agent in from its session (HRN-022). An agent that says it is not
// signed in gets a Sign in button, which opens a terminal tab running the agent's
// own command to sign in (HarnessPreset.SignIn), on the Node.js the agent runs on.
// The agent signs in by itself: what it asks for and what it keeps are its own, in
// its own files, and the app passes nothing on (HRN-008). How that command ended is
// all the app knows of it, and takes the sessions that asked for it out of their error.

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
		func(ctx context.Context, _ string) (environment.Environment, func(int), error) {
			env, done, err := e.signInEnv(ctx, ses)
			if err != nil {
				return nil, nil, err
			}
			ended, err := e.npxSignIn(ctx, p, env)
			if err != nil {
				done()
				return nil, nil, err
			}
			return env, func(code int) {
				ended()
				if d, ok := env.(*environment.Docker); ok {
					ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
					defer cancel()
					if err := d.KeepLogin(ctx, true); err != nil {
						log.Printf("session %s: %v", sid, err)
					}
				}
				if argv, _ := signInCommand(p, env); code == 0 && onlySignsIn(argv) {
					e.signedIn(ses, p.Name)
				}
				done()
			}, nil
		},
		func(env environment.Environment) (environment.TerminalSpec, error) { return e.signInSpec(p, env) })
}

// signInCommand is preset p's command to sign in, in env. inBox says that it is the program
// in a box's image: a box has no way to download another.
func signInCommand(p config.HarnessPreset, env environment.Environment) (argv []string, inBox bool) {
	d, container := env.(*environment.Docker)
	switch {
	case container && environment.Boxed(env) && p.Sandbox != nil && len(p.Sandbox.SignIn) > 0:
		return append([]string{d.Agent()}, p.Sandbox.SignIn...), true
	case container && len(p.SignInContainer) > 0:
		return p.SignInContainer, false
	}
	return p.SignIn, false
}

// onlySignsIn reports a command that is over once the user has signed in, so that its end
// says whether they did. One with no arguments is the agent itself, as Claude Code's is on
// this computer: that goes on after, and ends well without a login too.
func onlySignsIn(argv []string) bool {
	if pkg, args := npxRun(argv); pkg != "" {
		return len(args) > 0
	}
	return len(argv) > 1
}

// signedIn takes the sessions that wait for the user to sign their agent in out of their
// error, once the user did that from ses, and says so in them: ses itself, and those whose
// agent has the same login. agent is its name.
func (e *Engine) signedIn(ses session.Session, agent string) {
	ctx := context.Background()
	list, err := e.store.ListSessions(ctx)
	if err != nil {
		log.Printf("session %s: %v", ses.ID, err)
		return
	}
	login := e.loginOf(ses)
	for _, s := range list {
		if s.Status != session.StatusError || e.loginOf(s) != login || !e.asksToSignIn(ctx, s.ID) {
			continue
		}
		if e.DismissError(ctx, s.ID) == nil {
			e.emit(s.ID, event.Notice, event.NoticeData{Message: "Signed in to " + agent + ". Send your message again.", SignedIn: agent})
		}
	}
}

// asksToSignIn reports a session whose last error is that its agent is not signed in.
func (e *Engine) asksToSignIn(ctx context.Context, sid string) bool {
	ev, ok, err := e.store.LastError(ctx, sid)
	var d event.ErrorData
	return err == nil && ok && json.Unmarshal(ev.Data, &d) == nil && d.SignIn
}

// loginOf tells the logins of agents apart, by where the agent of session ses keeps its own:
// one for all of its sandboxes (ENV-012), one in each container of the user's, and on this
// computer one for each environment, whose variables may say where it is.
func (e *Engine) loginOf(ses session.Session) string {
	p, err := e.preset(ses.HarnessID)
	if err != nil {
		return ses.ID
	}
	envCfg, err := e.environmentOf(ses)
	switch {
	case err != nil || isSSH(envCfg):
		return ses.ID
	case envCfg.Boxed:
		return e.loginVolume(p)
	case envCfg.Kind == string(environment.KindDocker):
		return ses.ID
	}
	return envCfg.ID + " " + p.ID
}

// signInSpec is the terminal that runs preset p's command to sign in, in env.
func (e *Engine) signInSpec(p config.HarnessPreset, env environment.Environment) (environment.TerminalSpec, error) {
	argv, boxed := signInCommand(p, env)
	_, local := env.(*environment.Local)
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
