package engine

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/FinanceNik/Freeloop/internal/config"
	"github.com/FinanceNik/Freeloop/internal/event"
)

// HRN-024: the user can switch the check off for one session, and on again. The choice is
// in the transcript, so it holds after a restart, with the index lost too, and goes along
// to a fork and to a session on another profile.
func TestTheCheckCanBeSwitchedOffForASession(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s := builtinChecked(t, "")
	dir := s.e.dataDir
	s.set(t, "true")
	off := func(sid string) bool {
		t.Helper()
		ses, err := s.e.store.GetSession(ctx, sid)
		if err != nil {
			t.Fatal(err)
		}
		return ses.CheckOff
	}
	s.ask(t, "write notes.txt one")
	if off(s.sid) || statuses(s.checks(t)) != "running passed" {
		t.Fatalf("a session starts with its check on: off %v, %q", off(s.sid), statuses(s.checks(t)))
	}
	for range 2 {
		if err := s.e.SetSessionCheck(ctx, s.sid, false); err != nil {
			t.Fatal(err)
		}
	}
	s.ask(t, "write notes.txt two")
	if got := s.story(t); !off(s.sid) || !strings.HasSuffix(got, "passed idle user end_turn idle") {
		t.Errorf("switched off: %v, the session went %s", off(s.sid), got)
	}

	// A fork from before the switch has it off too, as the source has it now.
	evs, _ := s.e.Events(ctx, s.sid, 0, 0)
	changes, first := 0, int64(0)
	for _, ev := range evs {
		if ev.Type == event.CheckChanged {
			changes++
		}
		if ev.Type == event.UserMessageChunk && first == 0 {
			first = ev.Seq
		}
	}
	if changes != 1 {
		t.Errorf("switching off twice is recorded %d times", changes)
	}
	fork, err := s.e.ForkSession(ctx, s.sid, first)
	if err != nil || !off(fork.Session.ID) {
		t.Errorf("a fork has the check off: %v, %v", off(fork.Session.ID), err)
	}
	other, err := s.e.SaveProfile(config.Profile{ID: "other", Name: "Other", Provider: "doer", Model: "m"})
	if err != nil {
		t.Fatal(err)
	}
	next, err := s.e.SwitchProfile(ctx, s.sid, other.ID)
	if err != nil || !off(next.ID) {
		t.Errorf("continued on another profile, the check is off: %v, %v", off(next.ID), err)
	}

	// The index is rebuilt from the transcripts.
	s.e.Close()
	files, _ := filepath.Glob(filepath.Join(dir, "freeloop.db*"))
	if len(files) == 0 {
		t.Fatal("no index to lose")
	}
	for _, f := range files {
		os.Remove(f)
	}
	s.e = openTest(t, dir)
	defer s.e.Close()
	if !off(s.sid) || !off(fork.Session.ID) {
		t.Error("the choice is lost with the index")
	}
	if err := s.e.SetSessionCheck(ctx, s.sid, true); err != nil || off(s.sid) {
		t.Errorf("switched on again it is off: %v, %v", off(s.sid), err)
	}
}

// HRN-024: switched off while its check runs or before it, a session is not sent a
// failure any more.
func TestSwitchingTheCheckOffEndsItsRounds(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s := builtinChecked(t, "")
	gate := filepath.Join(t.TempDir(), "go")
	s.setCheck(t, config.Check{Command: "until test -f " + shPath(gate) + "; do sleep 0.05; done; exit 1"})
	if _, err := s.e.Prompt(ctx, s.sid, s.edit); err != nil {
		t.Fatal(err)
	}
	until(t, "the check to run", func() bool { return statuses(s.checks(t)) == "running" })
	if err := s.e.SetSessionCheck(ctx, s.sid, false); err != nil {
		t.Fatal(err)
	}
	os.WriteFile(gate, nil, 0o644)
	s.settle(t)
	if got, want := s.story(t), "user end_turn failed idle"; got != want {
		t.Errorf("the session went %s, want %s", got, want)
	}
}
