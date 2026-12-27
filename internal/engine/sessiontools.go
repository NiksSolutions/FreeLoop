package engine

import (
	"cmp"
	"context"
	"errors"
	"slices"

	"github.com/FinanceNik/Freeloop/internal/config"
	"github.com/FinanceNik/Freeloop/internal/event"
	"github.com/FinanceNik/Freeloop/internal/harness"
	"github.com/FinanceNik/Freeloop/internal/harness/acp"
	"github.com/FinanceNik/Freeloop/internal/harness/builtin"
	"github.com/FinanceNik/Freeloop/internal/session"
)

// SessionTools are the MCP servers and skills a session gets, by name, for its
// settings (issue 093).
type SessionTools struct {
	MCPServers []string `json:"mcpServers"`
	Skills     []string `json:"skills"`
	// Started says these are what a running external agent started with: a change
	// since reaches it at its next start.
	Started bool `json:"started"`
	// Changed says, for a running external agent, that its servers, its skills or the deny
	// rules passed on to it are no longer what it would start with now (SES-026).
	Changed bool `json:"changed"`
	// RestartPending says the agent restarts when its turn ends (RestartAgent).
	RestartPending bool `json:"restartPending"`
	// Folders are the folders the user added to the session (ENV-011), as a running
	// external agent started with them.
	Folders []string `json:"folders"`
	// FoldersDirect says a running external agent declared that it takes them, and was
	// given them as it started; one that did not reaches them through the app's file
	// requests alone (issue 099).
	FoldersDirect bool `json:"foldersDirect"`
	// denies are the user's deny rules as an external agent that takes them starts with
	// them (issue 186).
	denies []string
}

// SessionTools lists what session sid gets: for the built-in agent what is on now,
// since it looks its servers and skills up on every call; for an external agent that
// is running, what it started with; otherwise what it would start with.
func (e *Engine) SessionTools(ctx context.Context, sid string) (SessionTools, error) {
	ses, err := e.store.GetSession(ctx, sid)
	if err != nil {
		return SessionTools{}, err
	}
	e.mu.Lock()
	r := e.runtimes[sid]
	e.mu.Unlock()
	now, err := e.toolsNow(ctx, ses)
	if err != nil || r == nil || r.agentTools == nil {
		return now, err
	}
	out := *r.agentTools
	out.Changed = !slices.Equal(out.MCPServers, now.MCPServers) || !slices.Equal(out.Skills, now.Skills) || !slices.Equal(out.Folders, now.Folders) || !slices.Equal(out.denies, now.denies)
	r.mu.Lock()
	out.RestartPending = r.restart != ""
	r.mu.Unlock()
	return out, nil
}

// toolsNow are the servers and skills session ses gets now, or an external agent of
// its would start with.
func (e *Engine) toolsNow(ctx context.Context, ses session.Session) (SessionTools, error) {
	project := e.sessionProject(ctx, ses)
	prof, err := e.profileFor(project, ses.ProfileID)
	if err != nil {
		return SessionTools{}, err
	}
	servers := e.sessionServers(prof)
	if ses.HarnessID != builtin.ID {
		servers = e.openServers(ses.ID, prof)
	}
	var ids []string
	for _, s := range servers {
		ids = append(ids, s.ID)
	}
	out := SessionTools{MCPServers: e.serverNames(ids), Skills: []string{}, Folders: e.folderList(ses.ID)}
	skills := e.enabledSkills(project, prof)
	if ses.HarnessID != builtin.ID {
		skills = nil
		if preset, err := e.runnablePreset(ses.HarnessID); err == nil {
			if preset.Skills == config.SkillsClaudePlugin {
				skills = e.pluginSkills(project, prof)
			}
			out.denies = e.passedOn(ses, preset)
		}
	}
	for _, s := range skills {
		out.Skills = append(out.Skills, s.Name)
	}
	return out, nil
}

// startedTools are what an external agent is given as it starts: these servers, and
// the session's skills where its preset takes them as a plugin.
func (e *Engine) startedTools(servers []harness.MCPServerSpec, preset config.HarnessPreset, project session.Project, prof config.Profile) *SessionTools {
	ids := make([]string, 0, len(servers))
	for _, s := range servers {
		// The app's own helper server is not one of the user's (HRN-023).
		if !s.Own {
			ids = append(ids, s.Name)
		}
	}
	out := &SessionTools{MCPServers: e.serverNames(ids), Skills: []string{}, Started: true}
	if preset.Skills == config.SkillsClaudePlugin {
		for _, s := range e.pluginSkills(project, prof) {
			out.Skills = append(out.Skills, s.Name)
		}
	}
	return out
}

// passedOn are the session's deny rules as an agent with this preset gets them when it
// starts (issue 186).
func (e *Engine) passedOn(ses session.Session, preset config.HarnessPreset) []string {
	passed, _ := acp.PassedOn(preset, e.broker.DenyRules(ses.ID), cmp.Or(ses.Worktree, ses.ProjectRoot))
	return passed
}

// serverNames are the names the MCP page shows for these servers, or their IDs.
func (e *Engine) serverNames(ids []string) []string {
	out := make([]string, 0, len(ids))
	for _, id := range ids {
		if s, err := e.mcpServer(id); err == nil && s.Name != "" {
			out = append(out, s.Name)
			continue
		}
		out = append(out, id)
	}
	return out
}

// restartWhy is what the transcript says a restart was for.
const restartWhy = "to take up its MCP servers, skills, folders and deny rules as they are now"

// RestartAgent restarts session sid's external agent, so that it takes up what changed
// since it started, its MCP servers and skills (SES-026, issue 098): at once when it is
// idle, otherwise when its turn ends, so nothing in a turn is stopped and no waiting
// request is cancelled. The next message starts it again and loads the session, as
// after the idle stop (OQ-053). The built-in agent looks them up on every call and is
// never restarted.
func (e *Engine) RestartAgent(ctx context.Context, sid string) error {
	ses, err := e.store.GetSession(ctx, sid)
	if err != nil {
		return err
	}
	if ses.HarnessID == builtin.ID {
		return errors.New("the built-in agent takes up MCP servers and skills on every call; it needs no restart")
	}
	e.restartWhenIdle(sid, restartWhy)
	return nil
}

// restartForTrust restarts session ses's external agent when the user gave its project
// trust or took it back: an agent takes up a project's settings, or leaves them alone, as
// it starts (SEC-006). The built-in agent asks on every call.
func (e *Engine) restartForTrust(ses session.Session, trusted bool) {
	switch {
	case ses.HarnessID == builtin.ID:
	case trusted:
		e.restartWhenIdle(ses.ID, "to take up the project's own settings, which you trust now")
	default:
		e.restartWhenIdle(ses.ID, "to leave the project's own settings alone, which you no longer trust")
	}
}

// restartWhenIdle stops session sid's agent, saying why in the transcript: at once when it
// is idle, otherwise when its turn ends. One that is not running takes everything up at its
// next start.
func (e *Engine) restartWhenIdle(sid, why string) {
	e.mu.Lock()
	r := e.runtimes[sid]
	e.mu.Unlock()
	if r == nil {
		return
	}
	// Asked first, so a turn that ends between here and the stop below restarts it.
	r.mu.Lock()
	r.restart = why
	r.mu.Unlock()
	e.restartIdle(sid, why)
}

// restartIdle stops session sid's agent if it is idle, saying why in the transcript;
// a busy one is stopped when its turn ends (runtime.restart).
func (e *Engine) restartIdle(sid, why string) {
	if e.stopIfIdle(sid) {
		e.emit(sid, event.Notice, event.NoticeData{Message: "Freeloop restarted the agent " + why + "; it starts again with your next message, which loads this session."})
	}
}
