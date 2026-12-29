package acp

import (
	"context"
	"encoding/json"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	sdk "github.com/coder/acp-go-sdk"

	"github.com/FinanceNik/Freeloop/internal/config"
	"github.com/FinanceNik/Freeloop/internal/environment"
	"github.com/FinanceNik/Freeloop/internal/event"
	"github.com/FinanceNik/Freeloop/internal/harness"
	"github.com/FinanceNik/Freeloop/internal/harness/acp/acptest"
	"github.com/FinanceNik/Freeloop/internal/permission"
)

// elsewhere is an environment whose programs have other names for this computer's files, as
// those in a container on Windows do: /home/me/p is /there/home/me/p for them.
type elsewhere struct{ *environment.Local }

func (elsewhere) Inside(p string) string {
	return "/there/" + strings.TrimPrefix(filepath.ToSlash(p), "/")
}

func (elsewhere) Outside(p string) string {
	at, ok := strings.CutPrefix(p, "/there/")
	if !ok {
		return p
	}
	if runtime.GOOS != "windows" {
		at = "/" + at
	}
	return filepath.FromSlash(at)
}

func (e elsewhere) Opened(dir, name string) (string, bool) {
	if !strings.HasPrefix(name, "/") {
		name = e.Inside(dir) + "/" + name
	}
	return path.Clean(name), true
}

func (e elsewhere) Resolve(p string) string { return e.Local.Resolve(e.Outside(p)) }

// sessionElsewhere starts the reference agent on a project in such an environment, with
// another folder added to the session. vars are the agent's.
func sessionElsewhere(t *testing.T, vars map[string]string, id string) (s *session, env elsewhere, added string, broker *permission.Broker, rec *recorder) {
	t.Helper()
	home := environment.Canonical(t.TempDir())
	root, added := filepath.Join(home, "repo"), filepath.Join(home, "added")
	writeFile(t, filepath.Join(root, "notes.txt"), "hello")
	os.MkdirAll(added, 0o755)
	policy := permission.NewPolicy(home, filepath.Join(home, "appdata"))
	local, err := environment.NewLocal(environment.LocalOptions{Root: root, Guard: policy.Guard(root)})
	if err != nil {
		t.Fatal(err)
	}
	env, rec = elsewhere{local}, &recorder{}
	broker = permission.NewBroker(policy, func(_ string, typ event.Type, data any) { rec.emit(typ, data) })
	exe, _ := os.Executable()
	p := config.HarnessPreset{ID: "ref", Name: "Reference", Command: exe, Env: map[string]string{acptest.EnvVar: "1", acptest.FoldersVar: "1"}}
	for k, v := range vars {
		p.Env[k] = v
	}
	hs, err := Harness{Preset: p}.NewSession(context.Background(), harness.Params{
		SessionID: "ses", ExternalID: id, Env: env, Broker: broker, Mode: permission.ModeBypass, Emit: rec.emit,
		Folders: func() []harness.Folder { return []harness.Folder{{Path: added}} },
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { hs.Close() })
	return hs.(*session), env, added, broker, rec
}

// HRN-005, ENV-006: an agent whose environment has other names for the project's files is told
// those. Claude Code and Codex refused a session in a container on Windows, whose folder
// C:\Users\a\p is no path there.
func TestAnAgentIsToldItsOwnNamesForFiles(t *testing.T) {
	for _, c := range []struct {
		name string
		vars map[string]string
		id   string
	}{
		{name: "a new session"},
		{name: "one it goes on with", vars: map[string]string{acptest.LoadVar: "1"}, id: "earlier"},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			s, env, added, _, rec := sessionElsewhere(t, c.vars, c.id)
			prompt(t, s, "where")
			if got, want := said(rec), "; project "+env.Inside(env.Root()); !strings.HasSuffix(got, want) {
				t.Errorf("the agent said %q, not %q", got, want)
			}
			prompt(t, s, "folders")
			if got, want := said(rec), "folders: "+env.Inside(added); got != want {
				t.Errorf("the agent said %q, not %q", got, want)
			}
			// A file that goes with a message is where the agent finds it, and in the
			// conversation where it is. What is no file keeps its address.
			here := (&url.URL{Scheme: "file", Path: "/" + strings.TrimPrefix(filepath.ToSlash(filepath.Join(env.Root(), "a b.txt")), "/")}).String()
			there := (&url.URL{Scheme: "file", Path: env.Inside(filepath.Join(env.Root(), "a b.txt"))}).String()
			if _, err := s.Prompt(context.Background(), harness.Prompt{Text: "look", Resources: []harness.Resource{
				{Path: "a b.txt", URI: here, Link: true, Size: 5}, {Path: "docs: guide", URI: "docs://guide", Link: true, Size: 7},
			}}); err != nil {
				t.Fatal(err)
			}
			if got := rec.text(event.AgentMessageChunk); !strings.Contains(got, "link: a b.txt "+there+" 5") || !strings.Contains(got, "link: docs: guide docs://guide 7") {
				t.Errorf("the agent said %s, not %s", got, there)
			}
			if got := rec.text(event.UserMessageChunk); !strings.Contains(got, here) || strings.Contains(got, there) {
				t.Errorf("the conversation has %s, not %s", got, here)
			}
		})
	}
}

// And what it says of a file is recorded, shown and judged by the file's name here: a call and
// its changes, a question about one, and what it has the app read, write and run.
func TestWhatAnAgentSaysOfFilesIsByTheirNamesHere(t *testing.T) {
	s, env, _, broker, rec := sessionElsewhere(t, nil, "")
	notes := filepath.Join(env.Root(), "notes.txt")
	there, other := env.Inside(notes), env.Inside(filepath.Join(filepath.Dir(env.Root()), "other.txt"))

	place := func(p string) []any { return []any{map[string]any{"path": p}} }
	change := func(p string) []any {
		return []any{map[string]any{"type": "diff", "path": p, "oldText": "hello", "newText": "bye"}}
	}
	prompt(t, s, acptest.Script(
		acptest.Step{Send: map[string]any{"sessionUpdate": "tool_call", "toolCallId": "c1", "kind": "edit", "title": there, "locations": place(there), "content": change(there)}},
		acptest.Step{Send: map[string]any{"sessionUpdate": "tool_call_update", "toolCallId": "c1", "title": there, "locations": place(there), "content": change(there)}},
		acptest.Step{Send: map[string]any{"sessionUpdate": "tool_call", "toolCallId": "c2", "kind": "read", "title": other, "locations": place(other)}},
		// What only the environment has keeps its name.
		acptest.Step{Send: map[string]any{"sessionUpdate": "tool_call", "toolCallId": "c3", "kind": "read", "title": "/etc/hosts", "locations": place("/etc/hosts")}},
	))
	type call struct {
		ToolCallID, Title  string
		Locations, Content []struct{ Path string }
	}
	var calls []call
	rec.mu.Lock()
	for _, e := range rec.events {
		if e.Type == event.ToolCall || e.Type == event.ToolCallUpdate {
			var c call
			json.Unmarshal(e.Data, &c)
			calls = append(calls, c)
		}
	}
	rec.mu.Unlock()
	if len(calls) != 4 {
		t.Fatalf("calls = %+v", calls)
	}
	for i, want := range []struct{ title, path string }{{"notes.txt", notes}, {"notes.txt", notes}, {env.Outside(other), env.Outside(other)}, {"/etc/hosts", "/etc/hosts"}} {
		c := calls[i]
		if c.Title != want.title || c.Locations[0].Path != want.path || len(c.Content) > 0 && c.Content[0].Path != want.path {
			t.Errorf("the call is recorded as %+v, not as %+v", c, want)
		}
	}

	// A question about an edit, from an agent that says it only by the change it shows.
	ctx := context.Background()
	var req permission.Request
	broker.SetHooks(seenRequests{&req})
	if _, err := s.RequestPermission(ctx, sdk.RequestPermissionRequest{
		ToolCall: sdk.ToolCallUpdate{ToolCallId: "c4", Title: sdk.PatchSet(there), Kind: sdk.PatchSet(sdk.ToolKindEdit), Locations: sdk.PatchSet([]sdk.ToolCallLocation{{Path: there}}),
			Content: sdk.PatchSet([]sdk.ToolCallContent{sdk.ToolDiffContent(there, "bye", "hello")})},
		Options: []sdk.PermissionOption{{OptionId: "ok", Kind: sdk.PermissionOptionKindAllowOnce, Name: "ok"}},
	}); err != nil {
		t.Fatal(err)
	}
	var edit fileEdit
	json.Unmarshal(req.Input, &edit)
	if !slices.Equal(req.Paths, []string{notes}) || req.Title != "notes.txt" || edit.Path != notes {
		t.Errorf("asked about %q, titled %q, with the change of %q", req.Paths, req.Title, edit.Path)
	}

	if got, err := s.ReadTextFile(ctx, sdk.ReadTextFileRequest{Path: there}); err != nil || got.Content != "hello" {
		t.Errorf("the agent read %q, %v", got.Content, err)
	}
	if _, err := s.WriteTextFile(ctx, sdk.WriteTextFileRequest{Path: env.Inside(filepath.Join(env.Root(), "new.txt")), Content: "bye"}); err != nil {
		t.Error(err)
	}
	if b, _ := os.ReadFile(filepath.Join(env.Root(), "new.txt")); string(b) != "bye" {
		t.Errorf("the agent wrote %q", b)
	}

	// goose names a file as its model does, and from the folder it works in.
	s.agent = "goose"
	s.noteDelegate(map[string]any{"instructions": "go", "working_dir": env.Inside(filepath.Join(env.Root(), "sub"))})
	for name, want := range map[string][]string{
		there: {notes}, "notes.txt": {notes, filepath.Join(env.Root(), "sub", "notes.txt")},
	} {
		if got, unsaid := s.gooseFiles(name, true); unsaid || !slices.Equal(got, want) {
			t.Errorf("goose's %s is %q, not %q", name, got, want)
		}
	}
}
