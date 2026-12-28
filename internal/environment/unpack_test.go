package environment

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// entry is one member of a test archive: a folder (name ends in /), a file, a link when
// link is set, or, when global is, a tar's note about itself, as git archive writes one.
type entry struct {
	name, body, link, global string
	exec                     bool
}

func tarGz(t *testing.T, entries []entry) string {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for _, e := range entries {
		h := &tar.Header{Name: e.name, Mode: 0o644}
		switch {
		case e.global != "":
			h = &tar.Header{Typeflag: tar.TypeXGlobalHeader, Name: "pax_global_header", PAXRecords: map[string]string{"comment": e.global}}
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

// HRN-015: an agent's archive from the ACP registry may keep its program at the top,
// with no folder around it, and may be a .tar.bz2; a bare program is installed as it
// is, executable.
func TestUnpackAnAgentsArchive(t *testing.T) {
	plain := tarGz(t, []entry{{name: "./agent", body: "#!/bin/sh\n", exec: true}, {name: "lib/", body: ""}, {name: "lib/x", body: "x"}})
	dir := filepath.Join(t.TempDir(), "agent-1.0.0")
	if err := UnpackTree(dir, plain, ""); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "agent")); string(b) != "#!/bin/sh\n" {
		t.Errorf("agent = %q", b)
	}
	if bin, err := exec.LookPath("bzip2"); err == nil {
		bz := filepath.Join(t.TempDir(), "agent.tar.bz2")
		raw, _ := os.ReadFile(plain)
		gz, _ := gzip.NewReader(bytes.NewReader(raw))
		tarred, _ := io.ReadAll(gz)
		cmd := exec.Command(bin, "-c")
		cmd.Stdin = bytes.NewReader(tarred)
		out, err := cmd.Output()
		if err != nil {
			t.Fatal(err)
		}
		os.WriteFile(bz, out, 0o600)
		again := filepath.Join(t.TempDir(), "bz")
		if err := UnpackTree(again, bz, ""); err != nil {
			t.Fatalf("bzip2: %v", err)
		}
		if _, err := os.Stat(filepath.Join(again, "lib", "x")); err != nil {
			t.Errorf("bzip2: %v", err)
		}
	}
	if err := UnpackTree(filepath.Join(t.TempDir(), "out"), tarGz(t, []entry{{name: "../escape", body: "x"}}), ""); err == nil {
		t.Error("a name outside the folder was unpacked")
	}

	bare := filepath.Join(t.TempDir(), "download")
	os.WriteFile(bare, []byte("\x7fELF program"), 0o600)
	into := filepath.Join(t.TempDir(), "kimi-1.0.0")
	if err := InstallBinary(into, bare, "kimi"); err != nil {
		t.Fatal(err)
	}
	fi, err := os.Stat(filepath.Join(into, "kimi"))
	if err != nil || runtime.GOOS != "windows" && fi.Mode().Perm()&0o100 == 0 {
		t.Errorf("installed program: %v %v", fi, err)
	}
	if err := InstallBinary(into, bare, "../kimi"); err == nil {
		t.Error("a name with a folder was taken")
	}
}

// HRN-015 (issue 161): an agent's archive made by git archive, which begins with a note of the
// commit it is of, unpacks as any other, and the note makes no file.
func TestUnpackWhatGitArchived(t *testing.T) {
	archives := map[string]string{"by hand": tarGz(t, []entry{{global: "5d890ad"}, {name: "agent-1.0/"}, {name: "agent-1.0/agent", body: "#!/bin/sh\n", exec: true}})}
	if git, err := exec.LookPath("git"); err == nil {
		repo, out := t.TempDir(), filepath.Join(t.TempDir(), "agent.tar.gz")
		os.WriteFile(filepath.Join(repo, "agent"), []byte("#!/bin/sh\n"), 0o700)
		for _, args := range [][]string{{"init", "-q"}, {"add", "."}, {"-c", "user.name=t", "-c", "user.email=t@t", "commit", "-qm", "x"}, {"archive", "--prefix=agent-1.0/", "-o", out, "HEAD"}} {
			if b, err := exec.Command(git, append([]string{"-C", repo, "-c", "core.autocrlf=false"}, args...)...).CombinedOutput(); err != nil {
				t.Fatalf("git %v: %v %s", args, err, b)
			}
		}
		archives["by git"] = out
	}
	for by, archive := range archives {
		for _, top := range []string{"", "agent-1.0"} {
			dir := filepath.Join(t.TempDir(), "out")
			if err := UnpackTree(dir, archive, top); err != nil {
				t.Errorf("%s, under %q: %v", by, top, err)
				continue
			}
			in := dir
			if top == "" {
				in = filepath.Join(dir, "agent-1.0")
				if list, _ := os.ReadDir(dir); len(list) != 1 {
					t.Errorf("%s: it made %v", by, list)
				}
			}
			if b, _ := os.ReadFile(filepath.Join(in, "agent")); string(b) != "#!/bin/sh\n" {
				t.Errorf("%s, under %q: agent = %q", by, top, b)
			}
		}
	}
	// It is counted as any other entry, so an archive of nothing else ends too.
	many := make([]entry, maxTreeFiles+1)
	for i := range many {
		many[i].global = "x"
	}
	if err := UnpackTree(filepath.Join(t.TempDir(), "out"), tarGz(t, many), ""); err == nil {
		t.Error("an archive of notes alone, more than it may hold files, was unpacked")
	}
}

// HRN-015, HRN-022: whatever an archive holds, folders, files and links in any order,
// unpacking writes nothing outside its folder, as a tar or as a zip.
func FuzzUnpackStaysInItsFolder(f *testing.F) {
	f.Add([]byte{2, 1, 3, 2, 7, 3, 1, 25, 0})
	f.Add([]byte{2, 0, 3, 2, 1, 3, 1, 9, 0})
	f.Add([]byte{0, 4, 0, 1, 4, 0})
	f.Add([]byte{2, 0, 11, 2, 1, 3}) // "a" to "b/..", "b" to ".": a way out once both are there
	f.Fuzz(func(t *testing.T, data []byte) {
		if len(data) > 60 {
			return
		}
		pieces := []string{"a", "b", "..", ".", "c"}
		name := func(b byte) string {
			n := pieces[int(b)%len(pieces)]
			if b >= 5 {
				n += "/" + pieces[int(b/5)%len(pieces)]
			}
			return n
		}
		var entries []entry
		for i := 0; i+2 < len(data); i += 3 {
			e := entry{name: name(data[i+1])}
			switch data[i] % 3 {
			case 0:
				e.name += "/"
			case 1:
				e.body = "x"
			case 2:
				e.link = name(data[i+2])
			}
			entries = append(entries, e)
		}
		for _, archive := range []string{tarGz(t, entries), tarGz(t, append([]entry{{global: "x"}}, entries...)), zipOf(t, entries)} {
			root := t.TempDir()
			dir := filepath.Join(root, "x", "y", "out")
			os.MkdirAll(filepath.Join(root, "x", "y"), 0o700)
			unpacked := UnpackTree(dir, archive, "") == nil
			filepath.Walk(root, func(p string, fi os.FileInfo, err error) error {
				if err != nil {
					return nil
				}
				if !fi.IsDir() && !Within(filepath.Dir(p), dir) && filepath.Dir(p) != dir {
					t.Errorf("%v: %s was written outside the folder", entries, p)
				}
				// And no link in what was kept leads out of it.
				if real, err := filepath.EvalSymlinks(p); unpacked && fi.Mode()&os.ModeSymlink != 0 && err == nil && !Within(real, dir) {
					t.Errorf("%v: %s leads outside the folder, to %s", entries, p, real)
				}
				return nil
			})
		}
	})
}
