package acp

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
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

// boxed is an environment that says it is a container, and can start an agent as one can.
type boxed struct{ *environment.Local }

func (boxed) Kind() environment.Kind { return environment.KindDocker }

// SEC-015, issue 182: an agent is started with the files its preset has for it, or not at
// all. Gemini CLI goes on without a word when it cannot read the rules it is given, and then
// runs unasked what its own settings allow.
func TestAnAgentIsStartedWithItsFilesOrNotAtAll(t *testing.T) {
	exe, _ := os.Executable()
	files := map[string]string{"rules.toml": "ask"}
	for _, c := range []struct {
		name string
		// folder is where the files are, from the test's own folder, and made whether they are there.
		folder  string
		made    bool
		boxed   bool
		files   map[string]string
		args    []string
		says    string
		refused string
	}{
		{name: "in their folder", folder: "agent files", made: true, files: files, args: []string{"--x", "--rules={files}/rules.toml", "{files}"}, says: "arguments: --x|--rules=HOME/agent files/rules.toml|HOME/agent files"},
		{name: "in a container", folder: "agent files", made: true, boxed: true, files: files, args: []string{"--rules={files}/rules.toml"}, says: "arguments: --rules=HOME/agent files/rules.toml"},
		{name: "a preset without files", args: []string{"--rules={files}"}, says: "arguments: --rules={files}"},
		// Gemini CLI takes a comma for the end of a path.
		{name: "in a folder with a comma", folder: "a,b", made: true, files: files, args: []string{"--rules={files}/rules.toml"}, refused: "HOME/a,b"},
		{name: "in no folder", files: files, args: []string{"--rules={files}/rules.toml"}, refused: "Reference"},
		// The container was made before the app had files for the agent.
		{name: "in a container without them", folder: "agent files", boxed: true, files: files, args: []string{"--rules={files}/rules.toml"}, refused: "container"},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			home := environment.Canonical(t.TempDir())
			root := filepath.Join(home, "repo")
			os.MkdirAll(root, 0o755)
			fill := func(text string) string { return strings.ReplaceAll(text, "HOME", filepath.ToSlash(home)) }
			folder := ""
			if c.folder != "" {
				folder = filepath.ToSlash(filepath.Join(home, c.folder))
			}
			if c.made {
				writeFile(t, filepath.Join(folder, "rules.toml"), "ask")
			}
			policy := permission.NewPolicy(home, filepath.Join(home, "appdata"))
			local, err := environment.NewLocal(environment.LocalOptions{Root: root, Guard: policy.Guard(root), Env: map[string]string{"HOME": home}})
			if err != nil {
				t.Fatal(err)
			}
			var env environment.Environment = local
			if c.boxed {
				env = boxed{local}
			}
			rec := &recorder{}
			broker := permission.NewBroker(policy, func(_ string, typ event.Type, data any) { rec.emit(typ, data) })
			h := Harness{Preset: config.HarnessPreset{ID: "ref", Name: "Reference", Command: exe, Args: c.args, Files: c.files, Env: map[string]string{acptest.EnvVar: "1"}}, FilesDir: folder}
			s, err := h.NewSession(context.Background(), harness.Params{SessionID: "ses", Env: env, Broker: broker, Mode: permission.ModeAsk, Emit: rec.emit})
			if c.refused != "" {
				if err == nil {
					s.Close()
				}
				if err == nil || !strings.Contains(err.Error(), fill(c.refused)) || !strings.Contains(err.Error(), "Reference") {
					t.Errorf("want a refusal that names %s, got %v", fill(c.refused), err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			defer s.Close()
			prompt(t, s, "arguments")
			if got := said(rec); !strings.Contains(got, fill(c.says)) {
				t.Errorf("the agent said %q, want %q in it", got, fill(c.says))
			}
		})
	}
}

// GUI-006, issue 146: the request for a file an agent writes through the app shows what the
// write changes, as the built-in agent's edits do: the text there and the new one, or only
// what differs in a large file, since the request is kept in the transcript. What a file of
// secrets holds now is not read to show it.
func TestAWritesRequestShowsWhatItChanges(t *testing.T) {
	home := environment.Canonical(t.TempDir())
	root := filepath.Join(home, "repo")
	os.MkdirAll(root, 0o755)
	long := strings.Repeat("a line that stays as it is\n", 8000)
	writeFile(t, filepath.Join(root, "notes.txt"), "one\ntwo\n")
	writeFile(t, filepath.Join(root, "long.txt"), long+"the end\n"+long)
	writeFile(t, filepath.Join(root, ".env"), "TOKEN=there-now\n")
	writeFile(t, filepath.Join(home, "added", "more.txt"), "one\n")
	added := filepath.Join(home, "added")
	policy := permission.NewPolicy(home, filepath.Join(home, "appdata"))
	env, err := environment.NewLocal(environment.LocalOptions{Root: root, Guard: policy.Guard(root)})
	if err != nil {
		t.Fatal(err)
	}
	broker := permission.NewBroker(policy, func(string, event.Type, any) {})
	broker.SetFolders(func(string) []string { return []string{added} })
	folders := func() []harness.Folder { return []harness.Folder{{Path: added}} }
	s := &session{p: harness.Params{SessionID: "x", Broker: broker, Emit: func(event.Type, any) {}, Folders: folders}, env: env, mode: permission.ModeAsk, terms: map[string]*terminal{}}
	for _, c := range []struct {
		name, path, content string
		// old and new are the change shown; near says it is that line and a few around it.
		old, new string
		near     bool
	}{
		{name: "a file there is", path: "notes.txt", content: "one\n2\n", old: "one\ntwo\n", new: "one\n2\n"},
		{name: "a new file", path: "new.txt", content: "first\n", new: "first\n"},
		{name: "a long file", path: "long.txt", content: long + "an end\n" + long, old: "the end\n", new: "an end\n", near: true},
		{name: "a file of secrets", path: ".env", content: "TOKEN=new\n", new: "TOKEN=new\n"},
		{name: "a file in an added folder", path: "../added/more.txt", content: "one\ntwo\n", old: "one\n", new: "one\ntwo\n"},
	} {
		t.Run(c.name, func(t *testing.T) {
			path := filepath.Join(root, filepath.FromSlash(c.path))
			wrote := make(chan error, 1)
			go func() {
				_, err := s.WriteTextFile(context.Background(), sdk.WriteTextFileRequest{Path: path, Content: c.content})
				wrote <- err
			}()
			asked := waitForRequest(t, broker)
			broker.Decide(asked.ID, "reject_once", "", "")
			if err := <-wrote; err == nil {
				t.Error("a write the user refused went through")
			}
			var in struct {
				Path string
				Old  *string `json:"old_string"`
				New  *string `json:"new_string"`
			}
			json.Unmarshal(asked.Input, &in)
			if in.Path != path || in.Old == nil || in.New == nil {
				t.Fatalf("the request says %.200s", asked.Input)
			}
			if c.near {
				if !strings.Contains(*in.Old, c.old) || !strings.Contains(*in.New, c.new) || len(asked.Input) > 1000 {
					t.Errorf("the request, of %d bytes, says %.300s", len(asked.Input), asked.Input)
				}
			} else if *in.Old != c.old || *in.New != c.new {
				t.Errorf("shown %q to %q, want %q to %q", *in.Old, *in.New, c.old, c.new)
			}
		})
	}
}

// GUI-006, issue 146: an agent that says what an edit changes only in its request's content,
// as Gemini CLI does, is asked about with the change; one that gives its input keeps it.
func TestARequestsDiffIsShown(t *testing.T) {
	root := environment.Canonical(t.TempDir())
	policy := permission.NewPolicy(root, filepath.Join(root, "appdata"))
	env, err := environment.NewLocal(environment.LocalOptions{Root: root, Guard: policy.Guard(root)})
	if err != nil {
		t.Fatal(err)
	}
	broker := permission.NewBroker(policy, func(string, event.Type, any) {})
	s := &session{p: harness.Params{SessionID: "x", Broker: broker, Emit: func(event.Type, any) {}}, env: env, mode: permission.ModeAsk, calling: map[string]callSaid{}}
	diff := func(path string, before *string, after string) sdk.ToolCallContent {
		return sdk.ToolCallContent{Diff: &sdk.ToolCallContentDiff{Path: path, OldText: before, NewText: after}}
	}
	for _, c := range []struct {
		name    string
		input   any
		content []sdk.ToolCallContent
		want    string
	}{
		{name: "one", content: []sdk.ToolCallContent{sdk.ToolContent(sdk.TextBlock("why")), diff("/p/a.txt", sdk.Ptr("one\n"), "two\n")}, want: `{"path":"/p/a.txt","old_string":"one\n","new_string":"two\n"}`},
		{name: "a new file", content: []sdk.ToolCallContent{diff("/p/a.txt", nil, "two\n")}, want: `{"path":"/p/a.txt","old_string":"","new_string":"two\n"}`},
		{name: "two files", content: []sdk.ToolCallContent{diff("/p/a.txt", nil, "1"), diff("/p/b.txt", nil, "2")}, want: `{"edits":[{"path":"/p/a.txt","old_string":"","new_string":"1"},{"path":"/p/b.txt","old_string":"","new_string":"2"}]}`},
		{name: "beside an input", input: map[string]any{"file_path": "a.txt"}, content: []sdk.ToolCallContent{diff("/p/a.txt", nil, "1")}, want: `{"file_path":"a.txt"}`},
		{name: "beside an empty input", input: map[string]any{}, content: []sdk.ToolCallContent{diff("/p/a.txt", nil, "1")}, want: `{"path":"/p/a.txt","old_string":"","new_string":"1"}`},
		{name: "none", want: `null`},
	} {
		t.Run(c.name, func(t *testing.T) {
			answered := make(chan struct{})
			go func() {
				defer close(answered)
				s.RequestPermission(context.Background(), sdk.RequestPermissionRequest{
					ToolCall: sdk.ToolCallUpdate{ToolCallId: "c", Title: sdk.PatchSet("Edit"), Kind: sdk.PatchSet(sdk.ToolKindEdit), Locations: sdk.PatchSet([]sdk.ToolCallLocation{{Path: filepath.Join(root, "a.txt")}}), RawInput: given(c.input), Content: sdk.PatchSet(c.content)},
					Options:  []sdk.PermissionOption{{OptionId: "no", Name: "Deny", Kind: sdk.PermissionOptionKindRejectOnce}},
				})
			}()
			asked := waitForRequest(t, broker)
			broker.Decide(asked.ID, "no", "", "")
			<-answered
			if string(asked.Input) != c.want {
				t.Errorf("the request says %s, want %s", asked.Input, c.want)
			}
		})
	}
}

// waitForRequest is the request the user is asked next.
func waitForRequest(t *testing.T, broker *permission.Broker) permission.Request {
	t.Helper()
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(2 * time.Millisecond) {
		if list := broker.Pending(); len(list) > 0 {
			return list[0]
		}
	}
	t.Fatal("nothing was asked")
	return permission.Request{}
}
