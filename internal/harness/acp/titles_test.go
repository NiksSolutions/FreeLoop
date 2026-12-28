package acp

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	sdk "github.com/coder/acp-go-sdk"

	"github.com/FinanceNik/Freeloop/internal/environment"
	"github.com/FinanceNik/Freeloop/internal/event"
	"github.com/FinanceNik/Freeloop/internal/harness"
	"github.com/FinanceNik/Freeloop/internal/permission"
)

// A file's title names it as the app does, relative to the project or in full, on
// every system. Found on Windows: OpenCode, outside a git repository, titled
// C:\Users\test\Downloads\hello.txt "Users\test\Downloads\hello.txt", and the
// conversation and the Approvals panel showed it with its drive cut off.
func TestAFileTitleNamesTheFileAsTheAppDoes(t *testing.T) {
	for _, c := range []struct {
		title, root string
		paths       []string
		want        string
	}{
		// Windows: the drive cut off, either separator, the root in another case.
		{`Users\test\Downloads\hello.txt`, `C:\Users\test\Downloads`, []string{`C:\Users\test\Downloads\hello.txt`}, "hello.txt"},
		{`Users\test\Downloads\src\a.go`, `C:\Users\test\Downloads`, []string{`C:\Users\test\Downloads\src\a.go`}, "src/a.go"},
		{`C:\Users\test\Downloads\hello.txt`, `C:\Users\test\Downloads`, []string{`C:\Users\test\Downloads\hello.txt`}, "hello.txt"},
		{`C:/Users/test/Downloads/hello.txt`, `C:\Users\test\Downloads\`, []string{`C:\Users\test\Downloads\hello.txt`}, "hello.txt"},
		{`Users\test\Downloads\hello.txt`, `c:\users\TEST\downloads`, []string{`C:\Users\test\Downloads\hello.txt`}, "hello.txt"},
		{`hello.txt`, `C:\proj`, []string{`c:\PROJ\hello.txt`}, "hello.txt"},
		{`\\server\share\proj\a.txt`, `\\server\share\proj`, []string{`\\server\share\proj\a.txt`}, "a.txt"},
		// Outside the project it is shown in full, drive and all.
		{`Users\test\notes.txt`, `C:\Users\test\Downloads`, []string{`C:\Users\test\notes.txt`}, `C:\Users\test\notes.txt`},
		{`Users\test\Downloads2\a.txt`, `C:\Users\test\Downloads`, []string{`C:\Users\test\Downloads2\a.txt`}, `C:\Users\test\Downloads2\a.txt`},
		{`D:\data\a.txt`, `C:\proj`, []string{`D:\data\a.txt`}, `D:\data\a.txt`},
		{`Downloads`, `C:\Users\test\Downloads`, []string{`C:\Users\test\Downloads`}, `C:\Users\test\Downloads`},
		// macOS and Linux keep what they did, and the same title outside a repository.
		{"hello.txt", "/Users/test/proj", []string{"/Users/test/proj/hello.txt"}, "hello.txt"},
		{"src/a.go", "/Users/test/proj", []string{"/Users/test/proj/src/a.go"}, "src/a.go"},
		{"Users/test/proj/src/a.go", "/Users/test/proj", []string{"/Users/test/proj/src/a.go"}, "src/a.go"},
		{"/Users/test/proj/src/a.go", "/Users/test/proj/", []string{"/Users/test/proj/src/a.go"}, "src/a.go"},
		{"etc/hosts", "/Users/test/proj", []string{"/etc/hosts"}, "/etc/hosts"},
		// Case counts there, and a backslash is part of a name.
		{"Users/test/PROJ/a.go", "/Users/test/proj", []string{"/Users/test/PROJ/a.go"}, "/Users/test/PROJ/a.go"},
		{`b\c.go`, "/repo", []string{`/repo/a/b\c.go`}, `a/b\c.go`},
		// A title that is not one of the paths stays as the agent wrote it.
		{"Write hello.txt", `C:\proj`, []string{`C:\proj\hello.txt`}, "Write hello.txt"},
		{"ello.txt", `C:\proj`, []string{`C:\proj\hello.txt`}, "ello.txt"},
		{"write", "/repo", []string{"/repo/write"}, "write"},
		{"a.go", "/repo", []string{"src/a.go"}, "a.go"},
		{"a.go", "/repo", nil, "a.go"},
		{"", "/repo", []string{"/repo/a.go"}, ""},
		{`proj\a.go`, "/repo", []string{`C:\proj\a.go`}, `proj\a.go`},
	} {
		if got := fileTitle(c.title, c.root, c.paths); got != c.want {
			t.Errorf("fileTitle(%q, %q, %q) = %q, want %q", c.title, c.root, c.paths, got, c.want)
		}
	}
}

// The title an agent gives a call later, without its paths, is read against the paths
// the call named first, and a command's title is left alone. The permission request
// names the file the same way.
func TestAToolCallsTitleNamesItsFileRelativeToTheProject(t *testing.T) {
	home := environment.Canonical(t.TempDir())
	root := filepath.Join(home, "proj")
	os.MkdirAll(root, 0o755)
	policy := permission.NewPolicy(home, filepath.Join(home, "appdata"))
	env, err := environment.NewLocal(environment.LocalOptions{Root: root, Guard: policy.Guard(root)})
	if err != nil {
		t.Fatal(err)
	}
	rec := &recorder{}
	broker := permission.NewBroker(policy, func(string, event.Type, any) {})
	s := &session{p: harness.Params{SessionID: "x", Broker: broker, Emit: rec.emit}, env: env, mode: permission.ModeAsk, terms: map[string]*terminal{}}
	file := filepath.Join(root, "hello.txt")
	// As OpenCode titles it outside a git repository: without / or C:\.
	noRoot := strings.TrimLeft(file[len(filepath.VolumeName(file)):], `/\`)
	update := func(u sdk.SessionUpdate) {
		t.Helper()
		if err := s.SessionUpdate(context.Background(), sdk.SessionNotification{SessionId: "x", Update: u}); err != nil {
			t.Fatal(err)
		}
	}
	update(sdk.StartEditToolCall("w", "write", file, map[string]any{"filePath": file}))
	update(sdk.UpdateToolCall("w", sdk.WithUpdateStatus(sdk.ToolCallStatusCompleted), sdk.WithUpdateTitle(noRoot)))
	// The call ended, so a title after it is the agent's again.
	update(sdk.UpdateToolCall("w", sdk.WithUpdateTitle(noRoot)))
	update(sdk.SessionUpdate{ToolCall: &sdk.SessionUpdateToolCall{ToolCallId: "x1", Title: "proj", Kind: sdk.ToolKindExecute, Status: sdk.ToolCallStatusPending, Locations: []sdk.ToolCallLocation{{Path: root}}}})
	var titles []string
	rec.mu.Lock()
	for _, e := range rec.events {
		var d struct{ Title string }
		json.Unmarshal(e.Data, &d)
		titles = append(titles, d.Title)
	}
	rec.mu.Unlock()
	if want := []string{"write", "hello.txt", noRoot, "proj"}; !slices.Equal(titles, want) {
		t.Errorf("titles = %q, want %q", titles, want)
	}
	if _, ok := s.calling["w"]; ok {
		t.Errorf("what an ended call named is kept: %+v", s.calling)
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan struct{})
	go func() {
		defer close(done)
		s.RequestPermission(ctx, sdk.RequestPermissionRequest{
			ToolCall: sdk.ToolCallUpdate{ToolCallId: "p", Title: sdk.PatchSet(file), Kind: sdk.PatchSet(sdk.ToolKindEdit), Locations: sdk.PatchSet([]sdk.ToolCallLocation{{Path: file}})},
			Options:  []sdk.PermissionOption{{OptionId: "ok", Name: "Allow", Kind: sdk.PermissionOptionKindAllowOnce}},
		})
	}()
	deadline := time.Now().Add(5 * time.Second)
	for len(broker.Pending()) == 0 {
		if time.Now().After(deadline) {
			t.Fatal("the edit did not ask")
		}
		time.Sleep(time.Millisecond)
	}
	if got := broker.Pending()[0].Title; got != "hello.txt" {
		t.Errorf("the request's title = %q", got)
	}
	cancel()
	<-done
}
