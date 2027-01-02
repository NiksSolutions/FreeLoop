package engine

import (
	"archive/zip"
	"bytes"
	"compress/flate"
	"context"
	"errors"
	"os"
	"path/filepath"
	goruntime "runtime"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/FinanceNik/Freeloop/internal/config"
	"github.com/FinanceNik/Freeloop/internal/environment"
	"github.com/FinanceNik/Freeloop/internal/secrets"
)

func zipOf(t *testing.T, files map[string]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	w := zip.NewWriter(&buf)
	for name, body := range files {
		f, err := w.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		f.Write([]byte(body))
	}
	w.Close()
	return buf.Bytes()
}

// SKL-003 and SKL-005: skills are imported from ~/.claude/skills with
// provenance, re-importing shows what changed and never duplicates, the
// source stays untouched, and zips install after the same preview.
func TestImportAndInstallSkills(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	home, dir := t.TempDir(), t.TempDir()
	e, err := Open(Options{DataDir: dir, Secrets: secrets.NewMemory(), Home: home, Dev: true})
	if err != nil {
		t.Fatal(err)
	}
	defer e.Close()
	src := e.ClaudeSkillsDir()
	writeFiles(t, src, map[string]string{
		"commit-msg/SKILL.md":     "---\nname: commit-msg\ndescription: Write commit messages.\nmodel: sonnet\n---\nBody v1\n",
		"commit-msg/scripts/x.sh": "#!/bin/sh\necho hi\n",
		"commit-msg/references/a": "a",
		"broken/SKILL.md":         "---\nname: wrong\ndescription: x\n---\n",
		"not-a-skill/readme.txt":  "x",
	})
	before, _ := os.ReadFile(filepath.Join(src, "commit-msg", "SKILL.md"))

	cands, err := e.PreviewSkills(ctx, "~/.claude/skills")
	if err != nil {
		t.Fatal(err)
	}
	status := map[string]SkillCandidate{}
	for _, c := range cands {
		status[c.Name] = c
	}
	if len(cands) != 2 || status["commit-msg"].Status != "new" || status["broken"].Status != "invalid" ||
		!slices.Equal(status["commit-msg"].Scripts, []string{"scripts/x.sh"}) {
		t.Fatalf("preview = %+v", cands)
	}
	if done, err := e.InstallSkills(ctx, src, previewed(t, e, src, "commit-msg")); err != nil || !slices.Equal(done, []string{"commit-msg"}) {
		t.Fatalf("install = %v, %v", done, err)
	}
	if _, err := e.InstallSkills(ctx, src, previewed(t, e, src, "broken")); err == nil {
		t.Error("an invalid skill installed")
	}
	installed := filepath.Join(dir, SkillsDir, "commit-msg")
	if fi, err := os.Stat(filepath.Join(installed, "scripts", "x.sh")); err != nil || goruntime.GOOS != "windows" && fi.Mode()&0o100 == 0 {
		t.Errorf("script = %v, %v", fi, err)
	}
	prov, ok := config.ReadSkillProvenance(dir, "commit-msg")
	if !ok || prov.Source != src || prov.ImportedAt.IsZero() || prov.Digest == "" {
		t.Errorf("provenance = %+v, %v", prov, ok)
	}
	if after, _ := os.ReadFile(filepath.Join(src, "commit-msg", "SKILL.md")); !bytes.Equal(before, after) {
		t.Error("the source changed")
	}
	list, _ := e.ListSkills(ctx, "")
	if len(list.Skills) != 1 || list.Skills[0].Name != "commit-msg" {
		t.Errorf("store = %+v", list)
	}

	// Re-import: unchanged, then changed with a file-level diff.
	cands, _ = e.PreviewSkills(ctx, src)
	for _, c := range cands {
		if c.Name == "commit-msg" && (c.Status != "same" || c.Installed == nil) {
			t.Errorf("unchanged re-import = %+v", c)
		}
	}
	if done, _ := e.InstallSkills(ctx, src, previewed(t, e, src, "commit-msg")); len(done) != 0 {
		t.Errorf("an identical skill was rewritten: %v", done)
	}
	writeFiles(t, src, map[string]string{"commit-msg/SKILL.md": "---\nname: commit-msg\ndescription: Write commit messages.\n---\nBody v2\n", "commit-msg/new.md": "n"})
	os.Remove(filepath.Join(src, "commit-msg", "references", "a"))
	cands, _ = e.PreviewSkills(ctx, filepath.Join(src, "commit-msg"))
	if len(cands) != 1 || cands[0].Status != "changed" || !slices.Equal(cands[0].Changes, []string{"~ SKILL.md", "+ new.md", "- references/a"}) {
		t.Fatalf("changed preview = %+v", cands)
	}
	e.InstallSkills(ctx, filepath.Join(src, "commit-msg"), previewed(t, e, filepath.Join(src, "commit-msg"), "commit-msg"))
	if _, err := os.Stat(filepath.Join(installed, "references", "a")); !os.IsNotExist(err) {
		t.Error("a file removed upstream stayed in the store")
	}
	// One skill, plus the version the update replaced kept for a rollback
	// (SKL-006); no temporary folders left behind.
	entries, _ := os.ReadDir(filepath.Join(dir, SkillsDir))
	var names []string
	for _, en := range entries {
		names = append(names, en.Name())
	}
	if strings.Join(names, ",") != ".previous,commit-msg" {
		t.Errorf("store holds %v, want the skill and .previous (no duplicates or leftovers)", names)
	}

	// Zips: a skill at the top, named by its frontmatter; paths that leave
	// the archive are refused.
	zdir := t.TempDir()
	os.WriteFile(filepath.Join(zdir, "download.zip"), zipOf(t, map[string]string{"SKILL.md": "---\nname: zipped\ndescription: From a zip.\n---\nx\n", "scripts/run.py": "print(1)"}), 0o644)
	os.WriteFile(filepath.Join(zdir, "evil.zip"), zipOf(t, map[string]string{"s/SKILL.md": "---\nname: s\ndescription: x\n---\n", "../../outside": "x"}), 0o644)
	cands, err = e.PreviewSkills(ctx, filepath.Join(zdir, "download.zip"))
	if err != nil || len(cands) != 1 || cands[0].Name != "zipped" || cands[0].Status != "new" {
		t.Fatalf("zip preview = %+v, %v", cands, err)
	}
	if _, err := e.InstallSkills(ctx, filepath.Join(zdir, "download.zip"), previewed(t, e, filepath.Join(zdir, "download.zip"), "zipped")); err != nil {
		t.Fatal(err)
	}
	if _, err := e.PreviewSkills(ctx, filepath.Join(zdir, "evil.zip")); err == nil {
		t.Error("a zip escaping its folder was accepted")
	}
	if err := e.RemoveSkill("zipped"); err != nil {
		t.Fatal(err)
	}
	if list, _ := e.ListSkills(ctx, ""); len(list.Skills) != 1 {
		t.Errorf("after remove = %+v", list.Skills)
	}
}

// craftedZip holds n files that each unpack to size zeros, and states another size for them.
func craftedZip(t *testing.T, n, size int, states uint64) []byte {
	t.Helper()
	var packed, buf bytes.Buffer
	fw, err := flate.NewWriter(&packed, flate.BestSpeed)
	if err != nil {
		t.Fatal(err)
	}
	fw.Write(make([]byte, size))
	fw.Close()
	w := zip.NewWriter(&buf)
	for i := range n {
		f, err := w.CreateRaw(&zip.FileHeader{Name: "s/" + strconv.Itoa(i), Method: zip.Deflate, CompressedSize64: uint64(packed.Len()), UncompressedSize64: states})
		if err != nil {
			t.Fatal(err)
		}
		f.Write(packed.Bytes())
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// SKL-005: the sizes a zip states are its own word, so it is refused by what its files
// unpack to. Sizes that overflow when they are added up once kept the total under its cap,
// however much was read.
func TestAZipIsRefusedByWhatItUnpacksTo(t *testing.T) {
	t.Parallel()
	// Each file is longer than what is read of one, so the zip reader never gets to its end,
	// where it would compare the size with the one stated.
	if files, err := unzip(craftedZip(t, 5, maxSkillBytes+2, 1<<63)); err == nil || !strings.Contains(err.Error(), "too large") {
		t.Errorf("sizes that overflow: %d files unpacked, %v", len(files), err)
	}
	if files, err := unzip(craftedZip(t, 1, 1<<20, 10)); err == nil {
		t.Errorf("a file larger than it states: %d files unpacked", len(files))
	}
}

// fakeFile is a file's size as its folder lists it and as reading it finds it, which differ
// for a link.
type fakeFile struct{ listed, size int64 }

// fakeFolder is a folder of such files, which counts those that are read.
type fakeFolder struct {
	files []fakeFile
	body  []byte
	read  int
}

func (f *fakeFolder) ReadDir(string) ([]environment.FileInfo, error) {
	out := make([]environment.FileInfo, 0, len(f.files))
	for i, file := range f.files {
		out = append(out, environment.FileInfo{Name: strconv.Itoa(i), Size: file.listed})
	}
	return out, nil
}

func (f *fakeFolder) ReadFile(name string) ([]byte, error) {
	i, err := strconv.Atoi(name)
	if err != nil {
		return nil, err
	}
	if f.files[i].size > environment.MaxReadBytes {
		return nil, errors.New("files over 10 MB are not read")
	}
	f.read++
	return f.body[:f.files[i].size], nil
}

// SKL-005, SKL-006: a folder or a repository has the same total as a zip, and a file that
// does not fit in what is left of it is not read to find that out.
func TestASourceIsReadUpToItsTotal(t *testing.T) {
	t.Parallel()
	const most = environment.MaxReadBytes
	full := slices.Repeat([]fakeFile{{most, most}}, maxSourceBytes/most)
	with := func(files []fakeFile, more ...fakeFile) []fakeFile { return slices.Concat(files, more) }
	for _, c := range []struct {
		name  string
		files []fakeFile
		read  int
		err   error
	}{
		{"all there may be", full, len(full), nil},
		{"one file more", with(full, fakeFile{1, 1}), len(full), errSourceLimit},
		{"a link to a file that does not fit", with(full[1:], fakeFile{most / 2, most / 2}, fakeFile{20, most}), len(full) + 1, errSourceLimit},
		{"with a file no one reads", with(full, fakeFile{maxSourceBytes * 2, maxSourceBytes * 2}), len(full), nil},
		{"one file too many", slices.Repeat([]fakeFile{{}}, maxSourceFiles+1), maxSourceFiles, errSourceLimit},
	} {
		f := &fakeFolder{files: c.files, body: make([]byte, most)}
		if err := collect(f, ".", map[string][]byte{}); !errors.Is(err, c.err) || f.read != c.read {
			t.Errorf("%s: read %d files, %v; want %d, %v", c.name, f.read, err, c.read, c.err)
		}
	}
}

// previewed is what a preview of src showed of the named skills, for InstallSkills.
func previewed(t *testing.T, e *Engine, src string, names ...string) map[string]string {
	t.Helper()
	cands, _ := e.PreviewSkills(context.Background(), src)
	seen := map[string]string{}
	for _, c := range cands {
		if slices.Contains(names, c.Name) {
			seen[c.Name] = c.Digest
		}
	}
	return seen
}
