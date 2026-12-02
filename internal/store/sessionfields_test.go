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
