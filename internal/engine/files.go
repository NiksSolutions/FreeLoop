package engine

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/FinanceNik/Freeloop/internal/environment"
)

// The file tree and viewer (GUI-013): a browser of a session's folder, through
// its environment like every read, so protected paths stay refused. Markdown can
// be edited there (GUI-057); everything else is only shown. Which files the agent
// changed comes from the transcript and git, in the frontend.

// maxViewBytes caps a file shown in the viewer.
const maxViewBytes = 512 << 10

// FileEntry is one entry of a folder.
type FileEntry struct {
	Name string `json:"name"`
	// Path is relative to the session's folder, with /.
	Path  string `json:"path"`
	IsDir bool   `json:"isDir"`
	Size  int64  `json:"size"`
}

// FileView is a file's content for the viewer.
type FileView struct {
	Path      string `json:"path"`
	Text      string `json:"text"`
	Size      int64  `json:"size"`
	Binary    bool   `json:"binary"`
	Truncated bool   `json:"truncated"`
	// Version names the file's contents, for SaveFile to tell whether they changed.
	Version string `json:"version"`
	// ReadOnly is why the file cannot be edited here (GUI-057), "" when it can.
	ReadOnly string `json:"readOnly"`
}

// Why a file is only shown (FileView.ReadOnly).
const (
	// ReadOnlyKind: not a Markdown file.
	ReadOnlyKind = "kind"
	// ReadOnlySize: longer than what the viewer shows.
	ReadOnlySize = "size"
	// ReadOnlyPlace: where the app does not write, such as .claude, .freeloop and .git.
	ReadOnlyPlace = "place"
	// ReadOnlyText: not UTF-8, or with line endings of both kinds, which a text box
	// would change all through the file.
	ReadOnlyText = "text"
)

// maxPDFBytes is the largest PDF the viewer takes. It goes to the page whole.
const maxPDFBytes = 32 << 20

// PDFFile is a PDF's bytes for the viewer (GUI-035); they travel as base64.
type PDFFile struct {
	Path string `json:"path"`
	Data []byte `json:"data"`
}

// ViewPDF reads a PDF of a session's folder for the viewer, through the same environment
// as any file. Only a file that says it is one: the page hands these bytes to WebKit.
func (e *Engine) ViewPDF(ctx context.Context, sid, rel string) (PDFFile, error) {
	rel, err := cleanRel(rel)
	if err != nil || rel == "" {
		return PDFFile{}, errors.New("choose a file")
	}
	env, err := e.sessionEnv(ctx, sid)
	if err != nil {
		return PDFFile{}, err
	}
	abs, err := inSessionFolder(env, rel)
	if err != nil {
		return PDFFile{}, err
	}
	fi, err := env.FS().Stat(abs)
	if err != nil {
		return PDFFile{}, err
	}
	if fi.IsDir {
		return PDFFile{}, errors.New("that is a folder")
	}
	if fi.Size > maxPDFBytes {
		return PDFFile{}, fmt.Errorf("this PDF is %d MB, and only up to %d MB is shown here; open it in Preview", fi.Size>>20, maxPDFBytes>>20)
	}
	b, err := env.FS().ReadFile(abs)
	if err != nil {
		return PDFFile{}, err
	}
	if !bytes.HasPrefix(b, []byte("%PDF-")) {
		return PDFFile{}, errors.New("this file is named as a PDF but is not one")
	}
	return PDFFile{Path: rel, Data: b}, nil
}

// sessionEnv is the environment a session's files are read through: its
// runtime's, or a local one on its folder.
func (e *Engine) sessionEnv(ctx context.Context, sid string) (environment.Environment, error) {
	e.mu.Lock()
	r, ok := e.runtimes[sid]
	e.mu.Unlock()
	if ok {
		return r.env, nil
	}
	ses, err := e.store.GetSession(ctx, sid)
	if err != nil {
		return nil, err
	}
	if !environment.IsDir(ses.WorkRoot()) {
		return nil, missingRoot(ses)
	}
	return e.localEnv(ses.WorkRoot(), nil)
}

// inSessionFolder resolves rel, following links, and refuses it when that leads out
// of the session's folder: a repository's link to a file elsewhere on this computer is not
// the project's to show.
func inSessionFolder(env environment.Environment, rel string) (string, error) {
	abs := env.Resolve(rel)
	if !env.Contains(abs) {
		return "", errors.New("that leads outside the session's folder")
	}
	return abs, nil
}

// cleanRel checks a path relative to the session's folder.
func cleanRel(rel string) (string, error) {
	// A backslash is a separator on Windows, and filepath.ToSlash makes it one.
	rel = filepath.ToSlash(rel)
	rel = path.Clean("/" + strings.TrimPrefix(rel, "/"))[1:]
	if strings.HasPrefix(rel, "../") || rel == ".." {
		return "", errors.New("the path is outside the session's folder")
	}
	return rel, nil
}

// ListFolder lists a folder of a session's folder ("" for its root):
// folders first, then files, by name; .git is left out.
func (e *Engine) ListFolder(ctx context.Context, sid, rel string) ([]FileEntry, error) {
	rel, err := cleanRel(rel)
	if err != nil {
		return nil, err
	}
	env, err := e.sessionEnv(ctx, sid)
	if err != nil {
		return nil, err
	}
	dir, err := inSessionFolder(env, cmp.Or(rel, "."))
	if err != nil {
		return nil, err
	}
	infos, err := env.FS().ReadDir(dir)
	if err != nil {
		return nil, err
	}
	out := []FileEntry{}
	for _, fi := range infos {
		if fi.Name == ".git" {
			continue
		}
		out = append(out, FileEntry{Name: fi.Name, Path: path.Join(rel, fi.Name), IsDir: fi.IsDir, Size: fi.Size})
	}
	slices.SortFunc(out, func(a, b FileEntry) int {
		if a.IsDir != b.IsDir {
			if a.IsDir {
				return -1
			}
			return 1
		}
		return strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name))
	})
	return out, nil
}

// ViewFile reads a file of a session's folder for the viewer: text up to
// 512 KB, or a note that it is binary.
func (e *Engine) ViewFile(ctx context.Context, sid, rel string) (FileView, error) {
	rel, err := cleanRel(rel)
	if err != nil || rel == "" {
		return FileView{}, errors.New("choose a file")
	}
	env, err := e.sessionEnv(ctx, sid)
	if err != nil {
		return FileView{}, err
	}
	abs, err := inSessionFolder(env, rel)
	if err != nil {
		return FileView{}, err
	}
	fi, err := env.FS().Stat(abs)
	if err != nil {
		return FileView{}, err
	}
	if fi.IsDir {
		return FileView{}, errors.New("that is a folder")
	}
	v := FileView{Path: rel, Size: fi.Size}
	b, err := env.FS().ReadFile(abs)
	if err != nil {
		return FileView{}, err
	}
	v.Version, v.ReadOnly = fileVersion(b), ReadOnlyKind
	if len(b) > maxViewBytes {
		b, v.Truncated = b[:maxViewBytes], true
	}
	if bytes.IndexByte(b, 0) >= 0 {
		v.Binary = true
		return v, nil
	}
	v.Text = strings.ToValidUTF8(string(b), "�")
	v.ReadOnly = e.readOnlyWhy(ctx, sid, rel, b, v.Truncated)
	return v, nil
}

// readOnlyWhy is why the file at rel, which holds b, cannot be edited in the viewer.
func (e *Engine) readOnlyWhy(ctx context.Context, sid, rel string, b []byte, truncated bool) string {
	if !isMarkdown(rel) {
		return ReadOnlyKind
	}
	env, abs, err := e.hostFile(ctx, sid, rel)
	switch {
	case err != nil:
		return ReadOnlyPlace
	case !isMarkdown(abs):
		// A link named as Markdown to something else.
		return ReadOnlyKind
	case inClaudeDir(abs):
		return ReadOnlyPlace
	case e.broker.Policy().Guard(env.Root()).CheckWrite(abs) != nil:
		return ReadOnlyPlace
	case truncated:
		return ReadOnlySize
	case !utf8.Valid(b):
		return ReadOnlyText
	}
	if _, ok := lineEnding(b); !ok {
		return ReadOnlyText
	}
	return ""
}

// inClaudeDir reports a path in a .claude folder, a project's or the user's: Claude
// Code's settings, where the app never writes. A worktree Claude Code made in one is a
// project's files again.
func inClaudeDir(abs string) bool {
	parts := strings.Split(environment.FoldPath(filepath.ToSlash(abs)), "/")
	for i, part := range parts {
		if part == ".claude" && (i+1 == len(parts) || parts[i+1] != "worktrees") {
			return true
		}
	}
	return false
}

// isMarkdown reports a file the viewer shows formatted, as isMarkdownFile in
// frontend/src/paths.ts does.
func isMarkdown(name string) bool {
	switch strings.ToLower(filepath.Ext(name)) {
	case ".md", ".markdown":
		return true
	}
	return false
}

// lineEnding is how b's lines end, and false when they end in more than one way.
func lineEnding(b []byte) (string, bool) {
	crlf, lf, cr := bytes.Count(b, []byte("\r\n")), bytes.Count(b, []byte("\n")), bytes.Count(b, []byte("\r"))
	switch {
	case cr == 0:
		return "\n", true
	case cr == crlf && lf == crlf:
		return "\r\n", true
	}
	return "", false
}

// FileSave is what came of saving a file.
type FileSave struct {
	// File is the file as it is on disk now.
	File FileView `json:"file"`
	// Changed says nothing was written: the file is no longer the version the text was
	// written from, but File.
	Changed bool `json:"changed"`
}

// SaveFile writes text to a Markdown file of a session's folder, as the user edited it
// in the viewer (GUI-057). It is the user's own act, as an edit in their editor is, so
// nothing is asked; it goes through the same guards as any write. version is the
// file's when the text was written from it: one that changed since holds an agent's
// work or the user's own from elsewhere, and is not written over.
func (e *Engine) SaveFile(ctx context.Context, sid, rel, version, text string) (FileSave, error) {
	rel, err := cleanRel(rel)
	if err != nil || rel == "" {
		return FileSave{}, errors.New("choose a file")
	}
	env, abs, err := e.hostFile(ctx, sid, rel)
	if errors.Is(err, fs.ErrNotExist) {
		return FileSave{}, fmt.Errorf("%s is no longer there, so it was not saved; copy your text to keep it", rel)
	}
	if err != nil {
		return FileSave{}, err
	}
	b, err := env.FS().ReadFile(abs)
	if err != nil {
		return FileSave{}, err
	}
	if why := e.readOnlyWhy(ctx, sid, rel, b, len(b) > maxViewBytes); why != "" || bytes.IndexByte(b, 0) >= 0 {
		return FileSave{}, fmt.Errorf("%s cannot be edited here; open it in your editor", rel)
	}
	if fileVersion(b) != version {
		v, err := e.ViewFile(ctx, sid, rel)
		return FileSave{File: v, Changed: true}, err
	}
	// The page's text box ends every line with \n; the file keeps its own way.
	end, _ := lineEnding(b)
	out := []byte(strings.ReplaceAll(strings.ReplaceAll(text, "\r\n", "\n"), "\n", end))
	if len(out) > maxViewBytes {
		return FileSave{}, fmt.Errorf("%s would be over %d KB, more than is edited here; copy your text and open the file in your editor", rel, maxViewBytes>>10)
	}
	if !bytes.Equal(out, b) {
		if err := env.FS().WriteFile(abs, out); err != nil {
			return FileSave{}, err
		}
		e.gitChanged(sid)
	}
	v, err := e.ViewFile(ctx, sid, rel)
	return FileSave{File: v}, err
}

// hostFile finds a file of a session's folder on this computer, where that folder is
// for every environment, by its absolute path, following links.
func (e *Engine) hostFile(ctx context.Context, sid, rel string) (environment.Environment, string, error) {
	ses, err := e.store.GetSession(ctx, sid)
	if err != nil {
		return nil, "", err
	}
	env, err := e.localEnv(ses.WorkRoot(), nil)
	if err != nil {
		return nil, "", err
	}
	abs, err := inSessionFolder(env, rel)
	if err != nil {
		return nil, "", err
	}
	fi, err := env.FS().Stat(abs)
	if err != nil {
		return nil, "", err
	}
	if fi.IsDir {
		return nil, "", errors.New("choose a file")
	}
	return env, abs, nil
}

// FileOnHost returns the absolute path of a file in a session's folder, to
// open it in another app.
func (e *Engine) FileOnHost(ctx context.Context, sid, rel string) (string, error) {
	rel, err := cleanRel(rel)
	if err != nil || rel == "" {
		return "", errors.New("choose a file")
	}
	_, abs, err := e.hostFile(ctx, sid, rel)
	return abs, err
}

// OpenPDF shows a PDF of a session's folder in the app that only ever shows them.
func (e *Engine) OpenPDF(path string) error {
	if e.pdfArgv == nil {
		return errors.New("this build cannot open PDF files")
	}
	return e.openWith(path, e.pdfArgv)
}

// OpenInEditor opens a file in the user's text editor, which only ever shows it:
// an app chosen by the file's type would run a script behind a harmless name.
func (e *Engine) OpenInEditor(path string) error {
	if e.editorArgv == nil {
		return errors.New("this build cannot open files in an editor")
	}
	return e.openWith(path, e.editorArgv)
}

func (e *Engine) openWith(path string, argv func(string) []string) error {
	env, err := e.localEnv(filepath.Dir(path), nil)
	if err != nil {
		return err
	}
	res, err := env.Exec(context.Background(), environment.ExecSpec{Argv: argv(path), Timeout: 30 * time.Second})
	if err != nil {
		return err
	}
	if res.ExitCode != 0 {
		return fmt.Errorf("open %s: %s", path, strings.TrimSpace(res.Output))
	}
	return nil
}
