package engine

import (
	"context"

	"github.com/FinanceNik/Freeloop/internal/config"
	"github.com/FinanceNik/Freeloop/internal/harness"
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
	if r != nil && r.agentTools != nil {
		return *r.agentTools, nil
	}
	project := e.sessionProject(ctx, ses)
	prof, err := e.profileFor(project, ses.ProfileID)
	if err != nil {
		return SessionTools{}, err
	}
	var ids []string
	for _, s := range e.sessionServers(prof) {
		ids = append(ids, s.ID)
	}
	out := SessionTools{MCPServers: e.serverNames(ids), Skills: []string{}}
	skills := e.enabledSkills(project, prof)
	if ses.HarnessID != builtin.ID {
		skills = nil
		if preset, err := e.runnablePreset(ses.HarnessID); err == nil && preset.Skills == config.SkillsClaudePlugin {
			skills = e.pluginSkills(project, prof)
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
		ids = append(ids, s.Name)
	}
	out := &SessionTools{MCPServers: e.serverNames(ids), Skills: []string{}, Started: true}
	if preset.Skills == config.SkillsClaudePlugin {
		for _, s := range e.pluginSkills(project, prof) {
			out.Skills = append(out.Skills, s.Name)
		}
	}
	return out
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
