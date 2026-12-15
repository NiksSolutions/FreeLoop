package store

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/FinanceNik/Freeloop/internal/event"
	"github.com/FinanceNik/Freeloop/internal/session"
)

// Issue 093: an external agent switched to another model through its own options is
// on that model in its row, which the header, the sidebar and the session's settings
// show, after a rebuild from the transcript too; options naming no model leave it.
func TestAnAgentsModelOptionIsTheSessionsModel(t *testing.T) {
	dir := t.TempDir()
	ctx := context.Background()
	s, err := Open(Options{Dir: dir})
	if err != nil {
		t.Fatal(err)
	}
	ses, err := s.CreateSession(ctx, session.Session{HarnessID: "claude-code", ProjectRoot: "/tmp/p", Model: "profile-model", Mode: "ask"})
	if err != nil {
		t.Fatal(err)
	}
	effort := map[string]any{"type": "select", "id": "effort", "name": "Effort", "category": "thought_level", "currentValue": "high", "options": []any{}}
	model := map[string]any{"type": "select", "id": "model", "name": "Model", "category": "model", "currentValue": "agent-large", "options": []any{}}
	options := func(list ...any) {
		t.Helper()
		b, _ := json.Marshal(map[string]any{"configOptions": list})
		if _, err := s.Append(ctx, ses.ID, event.ConfigOptionUpdate, b); err != nil {
			t.Fatal(err)
		}
	}
	options(effort)
	if got, _ := s.GetSession(ctx, ses.ID); got.Model != "profile-model" {
		t.Errorf("options without a model changed it to %q", got.Model)
	}
	options(model, effort)
	if got, _ := s.GetSession(ctx, ses.ID); got.Model != "agent-large" || got.ProviderID != "" {
		t.Errorf("after the agent's model option: %q on %q", got.Model, got.ProviderID)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"freeloop.db", "freeloop.db-wal", "freeloop.db-shm", dbBackupName} {
		os.Remove(filepath.Join(dir, name))
	}
	s, err = Open(Options{Dir: dir})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if got, _ := s.GetSession(ctx, ses.ID); got.Model != "agent-large" {
		t.Errorf("rebuilt: %q", got.Model)
	}
}

// ENV-011: the folders added to a session are in its row from its folders_changed
// events, paths with spaces included, and come back from the transcript when the
// database is rebuilt.
func TestAddedFoldersAreInTheRow(t *testing.T) {
	dir := t.TempDir()
	ctx := context.Background()
	s, err := Open(Options{Dir: dir})
	if err != nil {
		t.Fatal(err)
	}
	ses, err := s.CreateSession(ctx, session.Session{HarnessID: "builtin", ProjectRoot: "/tmp/p", Mode: "ask"})
	if err != nil {
		t.Fatal(err)
	}
	if got, _ := s.GetSession(ctx, ses.ID); got.Folders == nil || len(got.Folders) != 0 {
		t.Errorf("a new session's folders: %#v", got.Folders)
	}
	folders := func(list ...string) {
		t.Helper()
		b, _ := json.Marshal(event.FoldersData{Folders: list})
		if _, err := s.Append(ctx, ses.ID, event.FoldersChanged, b); err != nil {
			t.Fatal(err)
		}
	}
	folders("/tmp/lib", "/tmp/Application Support/other")
	folders("/tmp/Application Support/other")
	if got, _ := s.GetSession(ctx, ses.ID); len(got.Folders) != 1 || got.Folders[0] != "/tmp/Application Support/other" {
		t.Errorf("folders: %#v", got.Folders)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"freeloop.db", "freeloop.db-wal", "freeloop.db-shm", dbBackupName} {
		os.Remove(filepath.Join(dir, name))
	}
	s, err = Open(Options{Dir: dir})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if got, _ := s.GetSession(ctx, ses.ID); len(got.Folders) != 1 || got.Folders[0] != "/tmp/Application Support/other" {
		t.Errorf("rebuilt: %#v", got.Folders)
	}
}

// ENV-011 (issue 097): a project's remembered folders are on its row, set by their own
// call; saving the project's other settings keeps them.
func TestAProjectRemembersFolders(t *testing.T) {
	ctx := context.Background()
	s, err := Open(Options{Dir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	p, err := s.CreateProject(ctx, session.Project{Name: "app", Root: "/tmp/app"})
	if err != nil {
		t.Fatal(err)
	}
	if got, _ := s.GetProject(ctx, p.ID); got.Folders == nil || len(got.Folders) != 0 {
		t.Errorf("a new project's folders: %#v", got.Folders)
	}
	if err := s.SetProjectFolders(ctx, p.ID, []string{"/tmp/lib", "/tmp/Shared Stuff"}); err != nil {
		t.Fatal(err)
	}
	got, _ := s.GetProject(ctx, p.ID)
	got.Muted = true
	if err := s.UpdateProject(ctx, got); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.ProjectByRoot(ctx, "/tmp/app"); len(got.Folders) != 2 || got.Folders[1] != "/tmp/Shared Stuff" || !got.Muted {
		t.Errorf("after saving its other settings: %+v", got)
	}
	if err := s.SetProjectFolders(ctx, "prj_none", nil); err == nil {
		t.Error("folders for a project that does not exist were saved")
	}
}
