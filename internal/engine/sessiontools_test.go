package engine

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/FinanceNik/Freeloop/internal/config"
)

// Issue 093: a session's settings list the MCP servers and skills it gets. The
// built-in agent looks them up on every call, so it gets what is on now; an external
// agent gets what it started with, and before it starts what it would start with.
func TestSessionToolsSaysWhatASessionGets(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	dir := t.TempDir()
	e, agent := referenceAgentSession(t, dir)
	defer e.Close()
	writeFiles(t, filepath.Join(dir, SkillsDir), map[string]string{
		"tidy/SKILL.md": "---\nname: tidy\ndescription: Tidy the code.\n---\nTidy it.\n",
	})
	e.forgetSkills()
	exe, _ := os.Executable()
	addServer := func(id string) {
		t.Helper()
		info, err := e.SaveMCPServer(SaveMCPServerRequest{Server: config.MCPServer{ID: id, Name: "Server " + id, Transport: "stdio", Command: exe, Env: map[string]string{"FREELOOP_MCP_TEST_SERVER": "1"}, Enabled: true}})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := e.ApproveMCPServer(ctx, id, info.Fingerprint); err != nil {
			t.Fatal(err)
		}
	}
	addServer("echo")
	builtin, _ := demoSession(t, e, "Built-in", "ask")

	got, err := e.SessionTools(ctx, agent.ID)
	if err != nil || got.Started || !slices.Equal(got.MCPServers, []string{"Server echo"}) || len(got.Skills) != 0 {
		t.Fatalf("the agent before it starts: %+v, %v", got, err)
	}
	ch, cancel := e.Subscribe()
	defer cancel()
	if _, err := e.Prompt(ctx, agent.ID, "hello"); err != nil {
		t.Fatal(err)
	}
	waitIdle(t, e, ch, agent.ID)
	addServer("late")
	if got, err = e.SessionTools(ctx, agent.ID); err != nil || !got.Started || !slices.Equal(got.MCPServers, []string{"Server echo"}) {
		t.Errorf("the agent running: %+v, %v", got, err)
	}
	if got, err = e.SessionTools(ctx, builtin.ID); err != nil || got.Started || !slices.Equal(got.MCPServers, []string{"Server echo", "Server late"}) || !slices.Equal(got.Skills, []string{"tidy"}) {
		t.Errorf("the built-in agent: %+v, %v", got, err)
	}
	if err := e.SetSkillEnabled(ctx, "tidy", "", false); err != nil {
		t.Fatal(err)
	}
	if got, _ = e.SessionTools(ctx, builtin.ID); len(got.Skills) != 0 {
		t.Errorf("a skill turned off still listed: %+v", got)
	}
}
