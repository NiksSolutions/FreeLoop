package permission

import (
	"errors"
	"path/filepath"
	"testing"

	"github.com/FinanceNik/Freeloop/internal/environment"
)

// ENV-011: a path in a folder added to the session is judged as the same path in the
// session's own folder would be, in every mode: inside, with the floor the first folder
// has (.git and .freeloop never written, a secret-named file asking, a file acted on
// later asking in accept-edits).
func TestAnAddedFolderIsJudgedAsTheSessionsOwn(t *testing.T) {
	b, _, home, root := setup(t)
	added := filepath.Join(home, "library")
	in := func(dir string) []Request {
		return []Request{
			{SessionID: "s", Tool: "write_file", Kind: KindEdit, Paths: []string{filepath.Join(dir, "a.go")}},
			{SessionID: "s", Tool: "write_file", Kind: KindEdit, Paths: []string{filepath.Join(dir, ".git", "config")}},
			{SessionID: "s", Tool: "write_file", Kind: KindEdit, Paths: []string{filepath.Join(dir, "sub", ".git", "hooks", "pre-commit")}},
			{SessionID: "s", Tool: "write_file", Kind: KindEdit, Paths: []string{filepath.Join(dir, ".freeloop", "hooks.yaml")}},
			{SessionID: "s", Tool: "write_file", Kind: KindEdit, Paths: []string{filepath.Join(dir, ".envrc")}},
			{SessionID: "s", Tool: "read_file", Kind: KindRead, Paths: []string{filepath.Join(dir, "a.go")}},
			{SessionID: "s", Tool: "read_file", Kind: KindRead, Paths: []string{filepath.Join(dir, ".env")}},
			{SessionID: "s", Tool: "grep", Kind: KindSearch, Paths: []string{dir}},
		}
	}
	own, other := in(root), in(added)
	for _, mode := range []Mode{ModeAsk, ModeAcceptEdits, ModePlan, ModeAuto, ModeBypass} {
		pc := Context{Mode: mode, Root: root, Folders: []string{added}}
		for i := range own {
			want, wantSettled := b.decide(pc, own[i], nil, nil)
			got, settled := b.decide(pc, other[i], nil, nil)
			if settled != wantSettled || got.Outcome != want.Outcome || got.Actor != want.Actor {
				t.Errorf("%s %s %s: %s by %s (settled %v), as its own folder's: %s by %s (settled %v)",
					mode, other[i].Tool, other[i].Paths[0], got.Outcome, got.Actor, settled, want.Outcome, want.Actor, wantSettled)
			}
		}
	}
}

// ENV-011: a folder that is not added stays outside: a write there is refused in every
// mode, and a read asks.
func TestAFolderNotAddedStaysOutside(t *testing.T) {
	b, _, home, root := setup(t)
	added, other := filepath.Join(home, "library"), filepath.Join(home, "other")
	pc := Context{Mode: ModeBypass, Root: root, Folders: []string{added}}
	write := Request{SessionID: "s", Tool: "write_file", Kind: KindEdit, Paths: []string{filepath.Join(other, "a.go")}}
	if d := decide(t, b, pc, write, ""); d.Outcome != Denied || d.Actor != ActorProtectedPath {
		t.Errorf("a write in a folder not added: %s by %s", d.Outcome, d.Actor)
	}
	// A folder whose name starts as an added one's does not count as inside it.
	sibling := Request{SessionID: "s", Tool: "write_file", Kind: KindEdit, Paths: []string{filepath.Join(added+"-old", "a.go")}}
	if d := decide(t, b, pc, sibling, ""); d.Outcome != Denied {
		t.Errorf("a write beside the added folder: %s by %s", d.Outcome, d.Actor)
	}
	read := Request{SessionID: "s", Tool: "read_file", Kind: KindRead, Paths: []string{filepath.Join(other, "a.go")}}
	if d := decide(t, b, Context{Mode: ModeAcceptEdits, Root: root, Folders: []string{added}}, read, "allow_once"); d.Actor != ActorUser {
		t.Errorf("a read in a folder not added was decided by %s", d.Actor)
	}
}

// ENV-011: the broker takes a session's added folders from its source when the caller
// does not name them, at every request, so adding and removing one holds at the next.
func TestTheBrokerAsksForASessionsFolders(t *testing.T) {
	b, _, home, root := setup(t)
	added := filepath.Join(home, "library")
	folders := map[string][]string{"s": {added}}
	b.SetFolders(func(sid string) []string { return folders[sid] })
	write := Request{SessionID: "s", Tool: "write_file", Kind: KindEdit, Paths: []string{filepath.Join(added, "a.go")}}
	pc := Context{Mode: ModeAcceptEdits, Root: root}
	if d := decide(t, b, pc, write, ""); d.Outcome != Allowed || d.Actor != ActorMode {
		t.Errorf("a write in the added folder: %s by %s", d.Outcome, d.Actor)
	}
	// Another session has not added it.
	other := write
	other.SessionID = "t"
	if d := decide(t, b, pc, other, ""); d.Outcome != Denied {
		t.Errorf("another session's write there: %s by %s", d.Outcome, d.Actor)
	}
	// Removed, the next write is outside again.
	delete(folders, "s")
	if d := decide(t, b, pc, write, ""); d.Outcome != Denied || d.Actor != ActorProtectedPath {
		t.Errorf("a write in the removed folder: %s by %s", d.Outcome, d.Actor)
	}
	// Explain judges as Request does.
	folders["s"] = []string{added}
	if v := b.Explain(pc, write, nil, nil); v.Outcome != string(Allowed) {
		t.Errorf("Explain: %+v", v)
	}
}

// ENV-011: the guard, the last line, writes in the session's folders as they are at
// each call, and refuses their .git and .freeloop.
func TestTheGuardTakesTheSessionsFolders(t *testing.T) {
	_, _, home, root := setup(t)
	added := filepath.Join(home, "library")
	var folders []string
	g := NewPolicy(home, filepath.Join(home, "appdata")).GuardFolders(root, func() []string { return folders })
	if err := g.CheckWrite(filepath.Join(added, "a.go")); !errors.Is(err, environment.ErrProtected) {
		t.Errorf("a write before the folder was added: %v", err)
	}
	folders = []string{added}
	if err := g.CheckWrite(filepath.Join(added, "a.go")); err != nil {
		t.Errorf("a write in the added folder: %v", err)
	}
	if err := g.CheckWrite(filepath.Join(root, "a.go")); err != nil {
		t.Errorf("a write in the session's folder: %v", err)
	}
	for _, p := range []string{filepath.Join(added, ".git", "config"), filepath.Join(added, ".freeloop", "rules.yaml")} {
		if err := g.CheckWrite(p); !errors.Is(err, environment.ErrProtected) {
			t.Errorf("CheckWrite %s: %v", p, err)
		}
	}
	folders = nil
	if err := g.CheckWrite(filepath.Join(added, "a.go")); !errors.Is(err, environment.ErrProtected) {
		t.Errorf("a write after the folder was removed: %v", err)
	}
}
