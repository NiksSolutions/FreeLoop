package engine

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/FinanceNik/Freeloop/internal/config"
	"github.com/FinanceNik/Freeloop/internal/secrets"
)

// RFC 7386's own examples, and a number that must keep its digits.
func TestMergePatch(t *testing.T) {
	t.Parallel()
	for _, c := range []struct{ doc, patch, want string }{
		{`{"a":"b"}`, `{"a":"c"}`, `{"a":"c"}`},
		{`{"a":"b"}`, `{"b":"c"}`, `{"a":"b","b":"c"}`},
		{`{"a":"b"}`, `{"a":null}`, `{}`},
		{`{"a":"b","b":"c"}`, `{"a":null}`, `{"b":"c"}`},
		{`{"a":["b"]}`, `{"a":"c"}`, `{"a":"c"}`},
		{`{"a":"c"}`, `{"a":["b"]}`, `{"a":["b"]}`},
		{`{"a":{"b":"c"}}`, `{"a":{"b":"d","c":null}}`, `{"a":{"b":"d"}}`},
		{`{"a":[{"b":"c"}]}`, `{"a":[1]}`, `{"a":[1]}`},
		{`{"e":null}`, `{"a":1}`, `{"a":1,"e":null}`},
		{`{"n":9007199254740993}`, `{"m":1}`, `{"m":1,"n":9007199254740993}`},
	} {
		got, err := mergePatch([]byte(c.doc), []byte(c.patch))
		if err != nil || string(got) != c.want {
			t.Errorf("%s + %s = %s, %v; want %s", c.doc, c.patch, got, err, c.want)
		}
	}
	if _, err := mergePatch([]byte(`{}`), []byte(`["a"]`)); err == nil {
		t.Error("a list was taken as a patch")
	}
}

// Issue 091: a window sends what it changed, and what others changed meanwhile stays.
func TestChangeSettingsKeepsWhatItDidNotChange(t *testing.T) {
	t.Parallel()
	e, err := Open(Options{DataDir: t.TempDir(), Secrets: secrets.NewMemory(), Home: t.TempDir(), WatchInterval: -1})
	if err != nil {
		t.Fatal(err)
	}
	defer e.Close()
	c := e.Config()
	c.UI.FontSize, c.UI.Language = 16, "de"
	if _, err := e.SaveSettings(c); err != nil {
		t.Fatal(err)
	}
	before := e.Config().Revision
	got, err := e.ChangeSettings(`{"ui":{"shortcuts":{"textLarger":"Meta+Shift+L"}}}`)
	if err != nil {
		t.Fatal(err)
	}
	if got.UI.Shortcuts["textLarger"] != "Meta+Shift+L" || got.UI.FontSize != 16 || got.UI.Language != "de" {
		t.Errorf("after the change: %+v", got.UI)
	}
	// Each config the engine holds is counted, so the window can drop an older answer.
	if got.Revision <= before || e.Config().Revision != got.Revision {
		t.Errorf("revision %d after %d, the engine's %d", got.Revision, before, e.Config().Revision)
	}
	if _, err := e.ChangeSettings(`{"revision":1}`); err != nil || e.Config().Revision != got.Revision+1 {
		t.Errorf("a revision sent was kept: %d, %v", e.Config().Revision, err)
	}
	got, err = e.ChangeSettings(`{"ui":{"shortcuts":{"textLarger":null}}}`)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := got.UI.Shortcuts["textLarger"]; ok || got.UI.FontSize != 16 {
		t.Errorf("after the Reset: %+v", got.UI)
	}
	if e.Config().UI.Language != "de" {
		t.Errorf("the engine's config: %+v", e.Config().UI)
	}
	for _, bad := range []string{`{"ui":{"fontSizee":12}}`, `["ui"]`, `{"ui":{"fontSize":"large"}}`} {
		if _, err := e.ChangeSettings(bad); err == nil {
			t.Errorf("%s was taken", bad)
		}
	}
	if e.Config().UI.FontSize != 16 {
		t.Errorf("a refused change changed the font size: %d", e.Config().UI.FontSize)
	}
}

// Changes from a window and the engine's own, made at once, are all kept.
func TestSettingsChangesAtOnceAreAllKept(t *testing.T) {
	t.Parallel()
	e, err := Open(Options{DataDir: t.TempDir(), Secrets: secrets.NewMemory(), Home: t.TempDir(), WatchInterval: -1})
	if err != nil {
		t.Fatal(err)
	}
	defer e.Close()
	const n = 20
	var wg sync.WaitGroup
	for i := range n {
		wg.Add(2)
		go func() {
			defer wg.Done()
			if _, err := e.ChangeSettings(fmt.Sprintf(`{"ui":{"shortcuts":{"s%d":"Meta+%d"}}}`, i, i)); err != nil {
				t.Error(err)
			}
		}()
		go func() {
			defer wg.Done()
			if err := e.SetSkillEnabled(context.Background(), fmt.Sprintf("skill-%d", i), "", false); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	c := e.Config()
	for i := range n {
		if c.UI.Shortcuts[fmt.Sprintf("s%d", i)] == "" {
			t.Errorf("shortcut s%d was dropped", i)
		}
		if !slices.Contains(c.Skills.Disabled, fmt.Sprintf("skill-%d", i)) {
			t.Errorf("skill-%d was dropped", i)
		}
	}
}

// SET-001: config.yaml edited by hand a moment ago, before the watch applied it, is not
// written over by the next change made in the app.
func TestAHandEditIsNotWrittenOver(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	e, err := Open(Options{DataDir: dir, Secrets: secrets.NewMemory(), Home: t.TempDir(), WatchInterval: -1})
	if err != nil {
		t.Fatal(err)
	}
	defer e.Close()
	if _, err := e.ChangeSettings(`{"ui":{"language":"de"}}`); err != nil {
		t.Fatal(err)
	}
	byHand := e.Config()
	byHand.UI.Language = "nl"
	if err := config.Save(dir, byHand); err != nil {
		t.Fatal(err)
	}
	later := time.Now().Add(time.Second)
	os.Chtimes(filepath.Join(dir, config.FileName), later, later)
	got, err := e.ChangeSettings(`{"ui":{"fontSize":17}}`)
	if err != nil {
		t.Fatal(err)
	}
	if got.UI.Language != "nl" || got.UI.FontSize != 17 {
		t.Errorf("after a change in the app: language %q, size %d", got.UI.Language, got.UI.FontSize)
	}
	if c, _, _ := config.Load(dir); c.UI.Language != "nl" {
		t.Errorf("the file says %q", c.UI.Language)
	}
}

// The merge the window's changes go through never panics, gives JSON, removes what a
// patch sets to null, and applied twice gives what it gave once.
func FuzzMergePatch(f *testing.F) {
	f.Add([]byte(`{"ui":{"fontSize":14,"shortcuts":{"a":"b"}},"hooks":[1]}`), []byte(`{"ui":{"shortcuts":{"a":null,"c":"d"}},"hooks":null}`))
	f.Add([]byte(`{"n":9007199254740993}`), []byte(`{"n":{"m":[]}}`))
	f.Add([]byte(`[]`), []byte(`{}`))
	f.Fuzz(func(t *testing.T, doc, patch []byte) {
		once, err := mergePatch(doc, patch)
		if err != nil {
			return
		}
		if !json.Valid(once) {
			t.Fatalf("not JSON: %s", once)
		}
		twice, err := mergePatch(once, patch)
		if err != nil || !bytes.Equal(once, twice) {
			t.Fatalf("applied twice: %s, then %s (%v)", once, twice, err)
		}
		var p, out map[string]any
		if json.Unmarshal(patch, &p) == nil && json.Unmarshal(once, &out) == nil {
			for k, v := range p {
				if _, kept := out[k]; v == nil && kept {
					t.Fatalf("%q set to null was kept: %s", k, once)
				}
			}
		}
	})
}

// config.yaml broken by hand a moment ago is not written over by a change in the app,
// which says why, and the settings in force stay as they were.
func TestABrokenHandEditIsNotWrittenOver(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	e, err := Open(Options{DataDir: dir, Secrets: secrets.NewMemory(), Home: t.TempDir(), WatchInterval: -1})
	if err != nil {
		t.Fatal(err)
	}
	defer e.Close()
	if _, err := e.ChangeSettings(`{"ui":{"language":"de"}}`); err != nil {
		t.Fatal(err)
	}
	broken := []byte("version: 1\nui: [half typed\n")
	file := filepath.Join(dir, config.FileName)
	if err := os.WriteFile(file, broken, 0o600); err != nil {
		t.Fatal(err)
	}
	later := time.Now().Add(time.Second)
	os.Chtimes(file, later, later)
	if _, err := e.ChangeSettings(`{"ui":{"fontSize":17}}`); err == nil || !strings.Contains(err.Error(), "cannot be read") {
		t.Errorf("a change over a broken file: %v", err)
	}
	if b, _ := os.ReadFile(file); string(b) != string(broken) {
		t.Errorf("the file was written over: %q", b)
	}
	if e.Config().UI.Language != "de" {
		t.Errorf("the settings in force: %+v", e.Config().UI)
	}
}
