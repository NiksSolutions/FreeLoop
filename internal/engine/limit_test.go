package engine

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/FinanceNik/Freeloop/internal/config"
	"github.com/FinanceNik/Freeloop/internal/event"
	"github.com/FinanceNik/Freeloop/internal/provider"
	"github.com/FinanceNik/Freeloop/internal/provider/scripted"
	"github.com/FinanceNik/Freeloop/internal/session"
)

// slow is a provider whose calls wait at a gate, counting how many run at
// once.
type slow struct {
	provider.Provider
	gate          chan struct{}
	running, peak atomic.Int32
}

func (s *slow) Stream(ctx context.Context, req provider.ChatRequest) (<-chan provider.Event, error) {
	n := s.running.Add(1)
	for {
		p := s.peak.Load()
		if n <= p || s.peak.CompareAndSwap(p, n) {
			break
		}
	}
	select {
	case <-s.gate:
	case <-ctx.Done():
	}
	ch, err := s.Provider.Stream(ctx, req)
	s.running.Add(-1)
	return ch, err
}

// OQ-013: a provider's cap holds across sessions, and a session that waits
// for a slot is shown as queued.
func TestProviderConcurrencyCap(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	e := openTest(t, t.TempDir())
	defer e.Close()
	ch, cancel := e.Subscribe()
	defer cancel()
	sp := &slow{Provider: scripted.New("p", scripted.Step{Text: "ok"}), gate: make(chan struct{})}
	e.mu.Lock()
	e.providers.built["p"] = &configuredProvider{cfg: config.Provider{ID: "p", Name: "p", Type: "scripted"}, p: sp, slots: make(chan struct{}, 2)}
	e.mu.Unlock()
	var sids []string
	for range 5 {
		ses, err := e.CreateSession(ctx, CreateSessionRequest{ProjectRoot: t.TempDir(), ProviderID: "p", Model: "m"})
		if err != nil {
			t.Fatal(err)
		}
		sids = append(sids, ses.ID)
	}
	queued := 0
	done := map[string]bool{}
	for _, sid := range sids {
		e.Prompt(ctx, sid, "go")
	}
	deadline := time.After(30 * time.Second)
	for len(done) < len(sids) {
		select {
		case ev := <-ch:
			if ev.Type == event.SessionStatus && strings.Contains(string(ev.Data), `"queued"`) {
				queued++
				// The two calls with a slot hold it at the gate until the other
				// three are seen waiting, however slowly the sessions start.
				if queued == 3 {
					close(sp.gate)
				}
			}
			if ev.Type == event.TurnEnded {
				done[ev.SID] = true
			}
		case <-deadline:
			t.Fatalf("sessions did not finish; %d were shown as queued", queued)
		}
	}
	if p := sp.peak.Load(); p > 2 {
		t.Errorf("%d calls ran at once on a provider capped at 2", p)
	}
}

// Issue 118: a commit message asked for on an idle session while every slot of its
// provider is taken shows the session queued until one frees (OQ-013), and leaves it
// idle once answered, not running: no turn runs. A pull request's text is asked for
// through the same call.
func TestASuggestionThatWaitedLeavesTheSessionIdle(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	repo := gitRepo(t)
	e := openTest(t, t.TempDir())
	defer e.Close()
	slots := make(chan struct{}, 1)
	e.mu.Lock()
	e.providers.built["p"] = &configuredProvider{cfg: config.Provider{ID: "p", Name: "p", Type: "scripted"}, p: scripted.New("p", scripted.Step{Text: "Change a"}), slots: slots}
	e.mu.Unlock()
	if _, err := e.SetProjectTrust(ctx, repo, true); err != nil {
		t.Fatal(err)
	}
	ses, err := e.CreateSession(ctx, CreateSessionRequest{ProjectRoot: repo, ProviderID: "p", Model: "m"})
	if err != nil {
		t.Fatal(err)
	}
	os.WriteFile(filepath.Join(repo, "a.txt"), []byte("changed\n"), 0o644)
	ch, unsub := e.Subscribe()
	defer unsub()
	// Another session's call holds the only slot.
	slots <- struct{}{}
	type reply struct {
		msg string
		err error
	}
	got := make(chan reply, 1)
	go func() {
		msg, err := e.SuggestCommitMessage(ctx, ses.ID)
		got <- reply{msg, err}
	}()
	deadline := time.After(10 * time.Second)
	for queued := false; !queued; {
		select {
		case ev := <-ch:
			queued = ev.SID == ses.ID && ev.Type == event.SessionStatus && strings.Contains(string(ev.Data), `"queued"`)
		case <-deadline:
			t.Fatal("the suggestion was not shown waiting for a slot")
		}
	}
	<-slots
	select {
	case r := <-got:
		if r.err != nil || r.msg != "Change a" {
			t.Fatalf("suggestion = %q, %v", r.msg, r.err)
		}
	case <-deadline:
		t.Fatal("the suggestion did not end once the slot was free")
	}
	now, err := e.store.GetSession(ctx, ses.ID)
	if err != nil {
		t.Fatal(err)
	}
	if now.Status != session.StatusIdle {
		t.Errorf("the session is %q after the suggestion, not idle", now.Status)
	}
}

// Issue 112: a session on an Ollama that accepts each request and sends nothing
// ends its turn with the stall error once the retries run out (PRV-010), and the
// provider's slots are free again. The retries' own waits make this take seconds.
// Not parallel: every provider goes by the times it shortens.
func TestASilentOllamaEndsTheTurn(t *testing.T) {
	defer func(s, l time.Duration) { provider.StallTimeout, provider.LoadTimeout = s, l }(provider.StallTimeout, provider.LoadTimeout)
	provider.StallTimeout, provider.LoadTimeout = 50*time.Millisecond, 100*time.Millisecond
	var chats atomic.Int32
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/show":
			io.WriteString(w, `{"capabilities":["completion","tools"],"model_info":{"qwen3.context_length":40960}}`)
		case "/api/chat":
			chats.Add(1)
			<-release
		}
	}))
	defer srv.Close()
	defer close(release)
	ctx := context.Background()
	e := openPlain(t, t.TempDir())
	defer e.Close()
	ch, unsub := e.Subscribe()
	defer unsub()
	info, err := e.SaveProvider(SaveProviderRequest{Name: "Ollama", Type: "ollama", BaseURL: srv.URL})
	if err != nil {
		t.Fatal(err)
	}
	ses, err := e.CreateSession(ctx, CreateSessionRequest{ProjectRoot: t.TempDir(), ProviderID: info.ID, Model: "qwen3:8b"})
	if err != nil {
		t.Fatal(err)
	}
	e.Prompt(ctx, ses.ID, "hi")
	var failed, stop string
	deadline := time.After(30 * time.Second)
	for stop == "" {
		select {
		case ev := <-ch:
			if ev.SID != ses.ID {
				continue
			}
			switch ev.Type {
			case event.Error:
				var d event.ErrorData
				json.Unmarshal(ev.Data, &d)
				failed = d.Message
			case event.TurnEnded:
				var d event.TurnEndedData
				json.Unmarshal(ev.Data, &d)
				stop = d.StopReason
			}
		case <-deadline:
			t.Fatalf("the turn did not end; %d chats were sent", chats.Load())
		}
	}
	if !strings.Contains(failed, provider.ErrStalled.Error()) || stop != "error" {
		t.Errorf("the turn ended with %q: %q", stop, failed)
	}
	// On a busy computer a request can run out of time before the server has seen it, so
	// the turn's own count says how often it tried.
	if n := chats.Load(); n > 4 || !strings.Contains(failed, "after 4 attempts") {
		t.Errorf("%d chats arrived and the turn ended with %q, not after one and three retries", n, failed)
	}
	cp, err := e.provider(info.ID)
	if err != nil {
		t.Fatal(err)
	}
	if n := len(cp.slots); n != 0 {
		t.Errorf("%d of the provider's slots are still taken", n)
	}
}
