package darwin

import (
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/FinanceNik/Freeloop/internal/environment"
)

// Issue 124: the folders above what a deny rule with a ** names keep their names, up to
// the project, which keeps its own; a folder with nothing it names below moves; only
// where a pattern's matches can lie is looked through; and a walk too long refuses.
func TestNoMoveFound(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("no sandbox reads these patterns on Windows (OQ-044)")
	}
	root := environment.Canonical(t.TempDir())
	for _, f := range []string{"src/a/b/keys/x", "src/c/notes", "lib/keys/y", "deep/sub/.env", "free/z"} {
		os.MkdirAll(filepath.Dir(filepath.Join(root, f)), 0o755)
		os.WriteFile(filepath.Join(root, f), nil, 0o644)
	}
	q := regexp.QuoteMeta(root)
	c := environment.Confinement{Write: []string{root}, NoMoveFinds: []string{
		"^" + q + `/src/(.*/)?keys/[^/]*$`,
		"^" + q + `/(.*/)?\.env$`,
	}}
	got, err := noMoveFound(c)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"deep", "deep/sub", "src", "src/a", "src/a/b", "src/a/b/keys"}
	for i := range want {
		want[i] = filepath.Join(root, want[i])
	}
	if !slices.Equal(got, want) {
		t.Errorf("kept %v, want %v", got, want)
	}
	if findStart(c.NoMoveFinds[0]) != filepath.Join(root, "src") || findStart(c.NoMoveFinds[1]) != root {
		t.Errorf("starts %q, %q", findStart(c.NoMoveFinds[0]), findStart(c.NoMoveFinds[1]))
	}
	if got, err := noMoveFound(environment.Confinement{Write: []string{root}}); got != nil || err != nil {
		t.Errorf("no rule with a ** walked: %v, %v", got, err)
	}
	was := maxFindWalk
	maxFindWalk = 3
	defer func() { maxFindWalk = was }()
	if _, err := noMoveFound(c); err == nil || !strings.Contains(err.Error(), "do not run") {
		t.Errorf("a walk past the limit: %v", err)
	}
}
