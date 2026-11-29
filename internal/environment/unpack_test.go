package environment

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// entry is one member of a test archive: a folder (name ends in /), a file, or a
// link when link is set.
type entry struct {
	name, body, link string
	exec             bool
}

func tarGz(t *testing.T, entries []entry) string {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for _, e := range entries {
		h := &tar.Header{Name: e.name, Mode: 0o644}
		switch {
		case e.link != "":
			h.Typeflag, h.Linkname = tar.TypeSymlink, e.link
		case strings.HasSuffix(e.name, "/"):
			h.Typeflag, h.Mode = tar.TypeDir, 0o755
		default:
			h.Typeflag, h.Size = tar.TypeReg, int64(len(e.body))
			if e.exec {
				h.Mode = 0o755
			}
		}
		if err := tw.WriteHeader(h); err != nil {
			t.Fatal(err)
		}
		tw.Write([]byte(e.body))
	}
	tw.Close()
	gz.Close()
	p := filepath.Join(t.TempDir(), "build.tar.gz")
	os.WriteFile(p, buf.Bytes(), 0o600)
	return p
}

func zipOf(t *testing.T, entries []entry) string {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for _, e := range entries {
		h := &zip.FileHeader{Name: e.name, Method: zip.Deflate}
		if e.link != "" {
			h.SetMode(os.ModeSymlink | 0o777)
		}
		w, err := zw.CreateHeader(h)
		if err != nil {
			t.Fatal(err)
		}
		w.Write([]byte(e.body + e.link))
	}
	zw.Close()
	p := filepath.Join(t.TempDir(), "build.zip")
	os.WriteFile(p, buf.Bytes(), 0o600)
	return p
}

// HRN-022: Node.js's archive is unpacked under the app's caches whole, its top
// folder dropped, its programs runnable and npm's links kept.
func TestUnpackTree(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "tools", "node")
	entries := []entry{
		{name: "node-v1/"},
		{name: "node-v1/bin/node", body: "#!/bin/sh\necho node\n", exec: true},
		{name: "node-v1/lib/node_modules/npm/bin/npx-cli.js", body: "npx"},
		{name: "node-v1/LICENSE", body: "MIT"},
	}
	if runtime.GOOS != "windows" {
		entries = append(entries, entry{name: "node-v1/bin/npx", link: "../lib/node_modules/npm/bin/npx-cli.js"})
	}
	if err := UnpackTree(dir, tarGz(t, entries), "node-v1"); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "LICENSE")); string(b) != "MIT" {
		t.Errorf("LICENSE = %q", b)
	}
	fi, err := os.Stat(filepath.Join(dir, "bin", "node"))
	if err != nil || runtime.GOOS != "windows" && fi.Mode()&0o100 == 0 {
		t.Errorf("bin/node: %v, %v", fi, err)
	}
	if runtime.GOOS != "windows" {
		if b, _ := os.ReadFile(filepath.Join(dir, "bin", "npx")); string(b) != "npx" {
			t.Errorf("bin/npx reads %q through its link", b)
		}
	}
	if _, err := os.Stat(dir + ".tmp"); !os.IsNotExist(err) {
		t.Errorf("the unpacking folder is left behind: %v", err)
	}

	// A Windows build is a zip; unpacking again replaces the folder whole.
	if err := UnpackTree(dir, zipOf(t, []entry{{name: "node-v2/node.exe", body: "exe"}, {name: "node-v2/node_modules/npm/bin/npx-cli.js", body: "npx"}}), "node-v2"); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "node.exe")); string(b) != "exe" {
		t.Errorf("node.exe = %q", b)
	}
	if _, err := os.Stat(filepath.Join(dir, "LICENSE")); !os.IsNotExist(err) {
		t.Errorf("the earlier build's files are still there: %v", err)
	}
}

// HRN-022: an archive that would write outside its folder, or put anything but
// files, folders and links inside it, is refused, and the folder the app had stays.
func TestUnpackTreeRefusesWhatLeavesItsFolder(t *testing.T) {
	base := t.TempDir()
	dir := filepath.Join(base, "node")
	if err := UnpackTree(dir, tarGz(t, []entry{{name: "top/kept", body: "old"}}), "top"); err != nil {
		t.Fatal(err)
	}
	bad := map[string][]entry{
		"a name that climbs":    {{name: "top/../evil", body: "x"}},
		"a name outside top":    {{name: "other/evil", body: "x"}},
		"an absolute name":      {{name: "top//etc/evil", body: "x"}},
		"a link that climbs":    {{name: "top/a", link: "../../evil"}},
		"an absolute link":      {{name: "top/a", link: "/etc"}},
		"a file through a link": {{name: "top/s", link: "."}, {name: "top/a", link: "s/.."}, {name: "top/a/evil", body: "x"}},
	}
	for name, entries := range bad {
		if runtime.GOOS == "windows" && entries[0].link != "" {
			continue
		}
		err := UnpackTree(dir, tarGz(t, entries), "top")
		if err == nil {
			t.Errorf("%s: unpacked", name)
		}
		t.Logf("%s: %v", name, err)
	}
	if err := UnpackTree(dir, zipOf(t, []entry{{name: "top/a", link: "x"}}), "top"); err == nil {
		t.Error("a link in a zip: unpacked")
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "kept")); string(b) != "old" {
		t.Errorf("the folder the app had is gone: %q", b)
	}
	matches, _ := filepath.Glob(filepath.Join(base, "*"))
	if len(matches) != 1 {
		t.Errorf("left beside it: %v", matches)
	}
	if _, err := os.Stat(filepath.Join(filepath.Dir(base), "evil")); !os.IsNotExist(err) {
		t.Errorf("a file was written outside: %v", err)
	}
}
