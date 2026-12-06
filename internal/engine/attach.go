package engine

import (
	"cmp"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"path"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"github.com/FinanceNik/Freeloop/internal/environment"
	"github.com/FinanceNik/Freeloop/internal/harness"
)

// Files attached to a message by their paths, dropped on a session or chosen with
// Attach (SES-019). A picture goes to the model as a picture and small text in the
// message, as files the window reads itself do; anything larger, or not text, is
// copied into the session's folder under attachDir and goes as its path, for the agent
// to read what it needs with its own tools. The copies stay (the user's choice,
// 2026-12-01). The folder keeps itself out of git, and so out of commits and of an SSH
// session's sync, and checkpoints leave it out.

// attachDir holds the copies, in the folder a session works in. Not inside .freeloop/,
// the project's settings, which only the user edits.
const attachDir = ".freeloop-attachments"

var (
	// maxAttachBytes is the most a copied file may hold; a variable for tests.
	maxAttachBytes int64 = 500 << 20
	// maxPictureBytes is the most a picture read for the window to scale may hold;
	// a larger one is copied.
	maxPictureBytes int64 = environment.MaxReadBytes
)

// AttachedFile is one file AttachFiles took: a picture or text for the window to
// add as it adds those it reads itself, a copy's path, or why it was not taken.
type AttachedFile struct {
	Name string `json:"name"`
	// Kind is "picture", "text" or "copied"; empty with Error.
	Kind string `json:"kind"`
	// Type is a picture's media type and Data its bytes in base64; Text is a text
	// file's text.
	Type string `json:"type"`
	Data string `json:"data"`
	Text string `json:"text"`
	// Path is a copy's place, relative to the session's folder, with slashes.
	Path  string `json:"path"`
	Bytes int64  `json:"bytes"`
	Error string `json:"error"`
}

// CopiedInput is a copy AttachFiles made, sent with a message.
type CopiedInput struct {
	Name string `json:"name"`
	Path string `json:"path"`
}

// AttachFiles takes files from this computer for sid's next message, each as the
// kind it is; one that cannot be taken says why in its Error.
func (e *Engine) AttachFiles(ctx context.Context, sid string, paths []string) ([]AttachedFile, error) {
	if len(paths) > maxMentions {
		return nil, fmt.Errorf("a message can carry %d files", maxMentions)
	}
	ses, err := e.store.GetSession(ctx, sid)
	if err != nil {
		return nil, err
	}
	if !environment.IsDir(ses.WorkRoot()) {
		return nil, missingRoot(ses)
	}
	// Written as the app writes into a project, through its guard.
	host, err := e.localEnv(ses.WorkRoot(), nil)
	if err != nil {
		return nil, err
	}
	remote := ""
	if c, err := e.environment(cmp.Or(ses.EnvironmentID, DefaultEnvironmentID)); err == nil && isSSH(c) {
		remote = c.Name
	}
	out := make([]AttachedFile, 0, len(paths))
	for _, p := range paths {
		out = append(out, e.attachOne(host, p, remote))
	}
	return out, nil
}

func (e *Engine) attachOne(host *environment.Local, p, remote string) AttachedFile {
	a := AttachedFile{Name: fileName(p)}
	fail := func(format string, args ...any) AttachedFile {
		a.Kind, a.Error = "", fmt.Sprintf(format, args...)
		return a
	}
	if !filepath.IsAbs(p) || a.Name == "" {
		return fail("%q is not a file on this computer", p)
	}
	// Read through an environment on the folder the file is in: a link the user chose is
	// followed first, as one named in a folder that leads out of it is not (issue 113).
	p = environment.Canonical(p)
	src, err := e.localEnv(filepath.Dir(p), nil)
	if err != nil {
		return fail("%s cannot be read: %v", a.Name, err)
	}
	fi, err := src.FS().Stat(p)
	switch {
	case errors.Is(err, environment.ErrProtected):
		return fail("%s is in a place Freeloop does not read: %v", a.Name, err)
	case err != nil:
		return fail("%s cannot be read: %v", a.Name, err)
	case fi.IsDir:
		return fail("%s is a folder; attach the files in it, or name its path in the message", a.Name)
	}
	a.Bytes = fi.Size
	if mt := pictureType(a.Name); mt != "" && fi.Size <= maxPictureBytes {
		if b, err := src.FS().ReadFile(p); err == nil {
			a.Kind, a.Type, a.Data = "picture", mt, base64.StdEncoding.EncodeToString(b)
			return a
		}
	}
	if fi.Size <= maxMentionBytes {
		if b, err := src.FS().ReadFile(p); err == nil && utf8.Valid(b) && !strings.ContainsRune(string(b), 0) {
			a.Kind, a.Text = "text", string(b)
			return a
		}
	}
	if remote != "" {
		return fail("%s is too large or not text to go in the message, and a copy made here does not reach %s, where this session works", a.Name, remote)
	}
	if fi.Size > maxAttachBytes {
		return fail("%s is %d MB; an attached file may be %d MB at most", a.Name, fi.Size>>20, maxAttachBytes>>20)
	}
	rel, err := copyAttachment(host, src, p, a.Name, fi.Size)
	if err != nil {
		return fail("%s could not be copied into the project: %v", a.Name, err)
	}
	a.Kind, a.Path = "copied", rel
	return a
}

// copyAttachment copies the file at p into attachDir under its own name, or with
// " (2)" and on before its extension when another file has it; the same file attached
// again is not copied twice. It returns the copy's path with slashes.
func copyAttachment(host, src *environment.Local, p, name string, size int64) (string, error) {
	ignore := filepath.Join(attachDir, ".gitignore")
	if _, err := host.FS().Stat(ignore); errors.Is(err, fs.ErrNotExist) {
		if err := host.FS().WriteFile(ignore, []byte("# Files attached to messages in Freeloop (SES-019), not part of the project.\n*\n")); err != nil {
			return "", err
		}
	}
	ext := filepath.Ext(name)
	base := strings.TrimSuffix(name, ext)
	var want string
	for i := 1; i <= 100; i++ {
		candidate := name
		if i > 1 {
			candidate = fmt.Sprintf("%s (%d)%s", base, i, ext)
		}
		rel := filepath.Join(attachDir, candidate)
		fi, err := host.FS().Stat(rel)
		if err == nil {
			if fi.Size != size {
				continue
			}
			if want == "" {
				if want, err = src.Hash(p); err != nil {
					return "", err
				}
			}
			if have, err := host.Hash(rel); err == nil && have == want {
				return path.Join(attachDir, candidate), nil
			}
			continue
		}
		if !errors.Is(err, fs.ErrNotExist) {
			return "", err
		}
		if _, err := host.CopyFrom(src, p, rel, maxAttachBytes); err != nil {
			return "", err
		}
		return path.Join(attachDir, candidate), nil
	}
	return "", fmt.Errorf("%s holds a hundred files named %s", attachDir, name)
}

// attachedCopies turns the copies sent with a message into links for its agent:
// each must be one AttachFiles made, in the session's attachDir.
func (e *Engine) attachedCopies(ctx context.Context, sid string, in []CopiedInput) ([]harness.Resource, error) {
	if len(in) == 0 {
		return nil, nil
	}
	env, err := e.sessionEnv(ctx, sid)
	if err != nil {
		return nil, err
	}
	out := make([]harness.Resource, 0, len(in))
	for _, c := range in {
		rel := path.Clean(c.Path)
		if path.Dir(rel) != attachDir || path.Base(rel) == ".gitignore" {
			return nil, fmt.Errorf("%s is not a file attached to this session", c.Name)
		}
		abs := env.Resolve(filepath.FromSlash(rel))
		if !env.Contains(abs) {
			return nil, fmt.Errorf("%s is not a file attached to this session", c.Name)
		}
		fi, err := env.FS().Stat(abs)
		if err != nil || fi.IsDir {
			return nil, fmt.Errorf("%s is no longer in %s", c.Name, attachDir)
		}
		out = append(out, harness.Resource{
			Path: rel,
			URI:  (&url.URL{Scheme: "file", Path: fileURIPath(filepath.ToSlash(abs))}).String(),
			Link: true,
			Size: fi.Size,
		})
	}
	return out, nil
}

// fileName is the last element of p, without control characters.
func fileName(p string) string {
	name := strings.Map(func(r rune) rune {
		if r < ' ' || r == 0x7f {
			return -1
		}
		return r
	}, filepath.Base(p))
	if name == "." || name == string(filepath.Separator) {
		return ""
	}
	return name
}

// pictureType is the media type of a picture agents read, by its name, or "".
func pictureType(name string) string {
	switch strings.ToLower(filepath.Ext(name)) {
	case ".png":
		return "image/png"
	case ".jpg", ".jpeg":
		return "image/jpeg"
	case ".gif":
		return "image/gif"
	case ".webp":
		return "image/webp"
	}
	return ""
}
