package engine

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/FinanceNik/Freeloop/internal/environment"
	"github.com/FinanceNik/Freeloop/internal/permission"
)

// SEC-022 (issue 094): a path protected from a session's settings is a deny rule with
// every tool on the path and what is under it. A read, a write and a search there are
// refused in every mode, bypass included; removing it lets the next call through; one
// protected for all sessions is a global rule another session obeys. Inside the
// session's folder its path is relative to it, as Allow always writes one.
func TestProtectAPathFromTheSession(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	e := openTest(t, t.TempDir())
	defer e.Close()
	ses, root := demoSession(t, e, "Protect", "ask")
	// As tools name them: /private/var, not /var, on a Mac.
	root = environment.Canonical(root)
	notes := filepath.Join(root, "notes")
	os.MkdirAll(notes, 0o755)
	os.WriteFile(filepath.Join(notes, "a.txt"), []byte("a"), 0o644)
	// The broker's own decision, as Settings → Policy asks it, so an allowed call does
	// not wait for hooks the session, not running, cannot run.
	verdict := func(sid string, mode permission.Mode, tool, p string) string {
		t.Helper()
		c, err := e.CheckPolicy(ctx, PolicyQuery{SessionID: sid, Mode: string(mode), Tool: tool, Path: p})
		if err != nil {
			t.Fatal(err)
		}
		return c.Outcome
	}

	r, err := e.ProtectPath(ctx, ses.ID, notes, false)
	if err != nil || r.Effect != permission.Deny || r.Tool != "*" || r.Path != "notes/**" || r.Scope != permission.ScopeSession {
		t.Fatalf("protected = %+v, %v", r, err)
	}
	for _, mode := range []permission.Mode{permission.ModeAsk, permission.ModeAcceptEdits, permission.ModeBypass} {
		if o := verdict(ses.ID, mode, "read", filepath.Join(notes, "a.txt")); o != "denied" {
			t.Errorf("%s: a read was %s", mode, o)
		}
		if o := verdict(ses.ID, mode, "edit", filepath.Join(notes, "b.txt")); o != "denied" {
			t.Errorf("%s: a write was %s", mode, o)
		}
		if o := verdict(ses.ID, mode, "search", notes); o != "denied" {
			t.Errorf("%s: a search was %s", mode, o)
		}
	}
	if !e.broker.Hidden(ses.ID, root, filepath.Join(notes, "a.txt")) {
		t.Error("a search of the whole folder would show what is protected")
	}
	if err := e.DeleteSessionRule(ses.ID, r); err != nil {
		t.Fatal(err)
	}
	if o := verdict(ses.ID, permission.ModeBypass, "read", filepath.Join(notes, "a.txt")); o != "allowed" {
		t.Errorf("after removing it, a read was %s", o)
	}

	// For every session, outside the folder: an absolute path, in the global rules.
	other := environment.Canonical(t.TempDir())
	g, err := e.ProtectPath(ctx, ses.ID, other, true)
	if err != nil || g.Scope != permission.ScopeGlobal || g.Path != filepath.ToSlash(other)+"/**" {
		t.Fatalf("protected for all = %+v, %v", g, err)
	}
	if !slices.ContainsFunc(e.ListRules(""), func(x permission.Rule) bool {
		return x.Scope == permission.ScopeGlobal && x.Path == g.Path && x.Effect == permission.Deny
	}) {
		t.Errorf("not among the global rules: %+v", e.ListRules(""))
	}
	second, _ := demoSession(t, e, "Another", "ask")
	if o := verdict(second.ID, permission.ModeBypass, "read", filepath.Join(other, "x")); o != "denied" {
		t.Errorf("another session's read was %s", o)
	}
	// A relative path is in the session's folder.
	if rel, err := e.ProtectPath(ctx, ses.ID, "notes/deep", false); err != nil || rel.Path != "notes/deep/**" {
		t.Errorf("a relative path: %+v, %v", rel, err)
	}
	if _, err := e.ProtectPath(ctx, ses.ID, "  ", false); err == nil {
		t.Error("an empty path was protected")
	}
}
