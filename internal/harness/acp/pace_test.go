package acp

import (
	"context"
	"fmt"
	"io"
	"os"
	"strings"
	"testing"
	"time"

	sdk "github.com/coder/acp-go-sdk"

	"github.com/FinanceNik/Freeloop/internal/config"
	"github.com/FinanceNik/Freeloop/internal/environment"
	"github.com/FinanceNik/Freeloop/internal/event"
	"github.com/FinanceNik/Freeloop/internal/harness"
	"github.com/FinanceNik/Freeloop/internal/harness/acp/acptest"
	"github.com/FinanceNik/Freeloop/internal/permission"
)

// SES-003: more notifications than the protocol library queues, handled slower than
// they come, all arrive in order and leave the connection open, those the library
// refuses among them.
func TestABurstOfNotificationsKeepsTheConnection(t *testing.T) {
	const n = 5000
	var in strings.Builder
	for i := range n {
		fmt.Fprintf(&in, `{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"x","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"%d "}}}}`+"\n", i)
		in.WriteString(`{"jsonrpc":"2.0","method":"quota/status_update","params":{}}` + "\n")
	}
	r, w := io.Pipe()
	go io.WriteString(w, in.String())
	defer w.Close()
	got, done := []string{}, make(chan struct{})
	s := &session{p: harness.Params{SessionID: "x", Emit: func(_ event.Type, data any) {
		if len(got)%500 == 0 {
			time.Sleep(20 * time.Millisecond)
		}
		got = append(got, data.(map[string]any)["content"].(map[string]any)["text"].(string))
		if len(got) == n {
			close(done)
		}
	}}}
	pace := newPaced(r)
	conn := sdk.NewClientSideConnection(pacedClient{guarded{s}, pace}, io.Discard, pace)
	select {
	case <-done:
	case <-conn.Done():
		t.Fatal("the connection closed")
	case <-time.After(60 * time.Second):
		t.Fatal("not everything arrived")
	}
	for i, text := range got {
		if text != fmt.Sprintf("%d ", i) {
			t.Fatalf("number %d is %q", i, text)
		}
	}
}

// A line longer than the reader's buffer comes through whole, and so does a last line
// that does not end.
func TestPacedGivesEveryByte(t *testing.T) {
	want := strings.Repeat("x", 300<<10) + "\nshort\n\nno end"
	got, err := io.ReadAll(newPaced(strings.NewReader(want)))
	if err != nil || string(got) != want {
		t.Errorf("%d bytes, want %d: %v", len(got), len(want), err)
	}
}

// SES-003: a session whose agent replays a long history is continued, and none of the
// history is recorded again.
func TestALongSessionIsContinued(t *testing.T) {
	home, root := t.TempDir(), t.TempDir()
	policy := permission.NewPolicy(home, home+"/appdata")
	env, err := environment.NewLocal(environment.LocalOptions{Root: root, Guard: policy.Guard(root), Shell: []string{"sh", "-c"}})
	if err != nil {
		t.Fatal(err)
	}
	rec := &recorder{}
	broker := permission.NewBroker(policy, func(_ string, typ event.Type, data any) { rec.emit(typ, data) })
	exe, _ := os.Executable()
	h := Harness{Preset: config.HarnessPreset{ID: "ref", Name: "Reference", Command: exe, Env: map[string]string{acptest.EnvVar: "1", acptest.LoadVar: "1", acptest.HistoryVar: "20000"}}}
	s, err := h.NewSession(context.Background(), harness.Params{SessionID: "ses", ExternalID: "earlier", Env: env, Broker: broker, Mode: permission.ModeAsk, Emit: rec.emit})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if id := s.(*session).ExternalID(); id != "earlier" {
		t.Errorf("continued %q", id)
	}
	if text := rec.text(event.AgentMessageChunk) + rec.text(event.ToolCall) + rec.text(event.Notice); text != "" {
		t.Errorf("recorded %.300s", text)
	}
}

// An agent that goes away while it replays leaves updates behind that are handled after
// the load failed; they are history all the same.
func TestAFailedLoadsHistoryIsNotRecorded(t *testing.T) {
	rec := &recorder{}
	s := &session{p: harness.Params{SessionID: "x", Emit: rec.emit}, notLoaded: "earlier"}
	for _, id := range []sdk.SessionId{"earlier", "new"} {
		s.SessionUpdate(context.Background(), sdk.SessionNotification{SessionId: id, Update: sdk.UpdateAgentMessageText("from " + string(id))})
	}
	if got := rec.text(event.AgentMessageChunk); strings.Contains(got, "from earlier") || !strings.Contains(got, "from new") {
		t.Errorf("recorded %s", got)
	}
}
