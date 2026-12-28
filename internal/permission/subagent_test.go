package permission

import (
	"context"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/FinanceNik/Freeloop/internal/event"
)

// bySession keeps what a broker records, a line for each event, by the session it is for.
type bySession struct {
	mu    sync.Mutex
	lines map[string][]string
}

func (r *bySession) emit(sid string, typ event.Type, data any) {
	line := string(typ)
	if s, ok := data.(event.SessionStatusData); ok {
		line = s.Status
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.lines[sid] = append(r.lines[sid], line)
}

// HRN-025: what a subagent asks is judged as its session's, by that session's rules, and is
// in both transcripts with its answer; in the session's alone when the subagent has none.
func TestWhatASubagentAsksIsInBothTranscripts(t *testing.T) {
	home := t.TempDir()
	root := filepath.Join(home, "repo")
	sink := &slowSink{rules: []Rule{{Effect: Deny, Tool: "shell", Command: "rm *", Scope: ScopeSession}}}
	for _, c := range []struct {
		by          *Subagent
		theirs, own string
	}{
		{nil, "permission_requested waiting_permission running permission_decided permission_decided", ""},
		{&Subagent{SessionID: "c", Name: "Look"}, "permission_requested waiting_permission running permission_decided permission_decided", "permission_requested permission_decided permission_decided"},
		{&Subagent{Name: "Look"}, "permission_requested waiting_permission running permission_decided permission_decided", ""},
	} {
		rec := &bySession{lines: map[string][]string{}}
		b := NewBroker(NewPolicy(home, filepath.Join(home, "data")), rec.emit)
		b.SetRules(sink, sink)
		pc := Context{Mode: ModeAsk, Root: root}
		if d := decide(t, b, pc, Request{SessionID: "s", Subagent: c.by, Tool: "shell", Kind: KindExecute, Command: "make test"}, "allow_once"); d.Outcome != Allowed || d.Subagent != c.by {
			t.Errorf("%+v: decided %+v", c.by, d)
		}
		if d := decide(t, b, pc, Request{SessionID: "s", Subagent: c.by, Tool: "shell", Kind: KindExecute, Command: "rm x"}, ""); d.Outcome != Denied {
			t.Errorf("%+v: the session's deny rule does not hold: %+v", c.by, d)
		}
		if got := strings.Join(rec.lines["s"], " "); got != c.theirs {
			t.Errorf("%+v: the session has %q, want %q", c.by, got, c.theirs)
		}
		if got := strings.Join(rec.lines["c"], " "); got != c.own {
			t.Errorf("%+v: the subagent's session has %q, want %q", c.by, got, c.own)
		}
	}
}

// A session that asks two things at once waits until both are answered.
func TestASessionWaitsForItsLastAnswer(t *testing.T) {
	home := t.TempDir()
	rec := &bySession{lines: map[string][]string{}}
	b := NewBroker(NewPolicy(home, filepath.Join(home, "data")), rec.emit)
	var both sync.WaitGroup
	for _, command := range []string{"make a", "make b"} {
		both.Go(func() {
			b.Request(context.Background(), Context{Mode: ModeAsk, Root: home}, Request{SessionID: "s", Tool: "shell", Kind: KindExecute, Command: command})
		})
	}
	statuses := func() []string {
		rec.mu.Lock()
		defer rec.mu.Unlock()
		return slices.DeleteFunc(slices.Clone(rec.lines["s"]), func(l string) bool { return strings.HasPrefix(l, "permission_") })
	}
	for deadline := time.Now().Add(5 * time.Second); len(statuses()) < 2; time.Sleep(time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("two requests do not wait side by side")
		}
	}
	for _, r := range b.Pending() {
		if err := b.Decide(r.ID, "allow_once", "", ""); err != nil {
			t.Fatal(err)
		}
	}
	both.Wait()
	got := statuses()
	if want := []string{"waiting_permission", "waiting_permission", "waiting_permission", "running"}; !slices.Equal(got, want) {
		t.Errorf("the session is %q, want %q", got, want)
	}
}
