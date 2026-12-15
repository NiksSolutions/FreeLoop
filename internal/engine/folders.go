package engine

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	"github.com/FinanceNik/Freeloop/internal/environment"
	"github.com/FinanceNik/Freeloop/internal/event"
	"github.com/FinanceNik/Freeloop/internal/harness"
	"github.com/FinanceNik/Freeloop/internal/harness/builtin"
	"github.com/FinanceNik/Freeloop/internal/session"
)

// maxFolders caps the folders added to one session (ENV-011).
const maxFolders = 8

// SessionFolders is what a session's Settings tab shows of its folders (ENV-011): those
// added besides its own, and why it can take none when it cannot yet.
type SessionFolders struct {
	Folders []string `json:"folders"`
	// Refusal says why this session cannot take another folder; "" when it can.
	Refusal string `json:"refusal"`
}

// SessionFolders returns a session's added folders and whether it can take more.
func (e *Engine) SessionFolders(ctx context.Context, sid string) (SessionFolders, error) {
	ses, err := e.store.GetSession(ctx, sid)
	if err != nil {
		return SessionFolders{}, err
	}
	return SessionFolders{Folders: slices.Clone(ses.Folders), Refusal: e.foldersRefusal(ses)}, nil
}

// AddFolder gives a session another folder, which it reads and writes in as in its
// own, with the same floor: its .git and .freeloop never written, secret-named files
// asking (ENV-011). Only the user's call in the app reaches this; the transcript
// records it, so it holds after a restart. Adding one the session has changes nothing.
func (e *Engine) AddFolder(ctx context.Context, sid, path string) ([]string, error) {
	ses, err := e.store.GetSession(ctx, sid)
	if err != nil {
		return nil, err
	}
	if why := e.foldersRefusal(ses); why != "" {
		return nil, errors.New(why)
	}
	folder, err := e.folderToAdd(ses, path)
	if err != nil {
		return nil, err
	}
	if slices.ContainsFunc(ses.Folders, func(f string) bool { return sameFolder(f, folder) }) {
		return slices.Clone(ses.Folders), nil
	}
	if len(ses.Folders) >= maxFolders {
		return nil, fmt.Errorf("a session takes at most %d folders besides its own", maxFolders)
	}
	folders := append(slices.Clone(ses.Folders), folder)
	e.emit(sid, event.FoldersChanged, event.FoldersData{Folders: folders})
	return folders, nil
}

// RemoveFolder takes a folder the user added away from a session again: the next call
// there is outside it.
func (e *Engine) RemoveFolder(ctx context.Context, sid, path string) ([]string, error) {
	ses, err := e.store.GetSession(ctx, sid)
	if err != nil {
		return nil, err
	}
	i := slices.IndexFunc(ses.Folders, func(f string) bool { return sameFolder(f, path) })
	if i < 0 {
		return nil, fmt.Errorf("this session has no folder %s", path)
	}
	folders := slices.Delete(slices.Clone(ses.Folders), i, i+1)
	e.emit(sid, event.FoldersChanged, event.FoldersData{Folders: folders})
	return folders, nil
}

// foldersRefusal says why a session cannot work in more than its own folder yet, or "".
// The built-in agent on this computer can; an external agent, a sandbox, a container and
// another computer cannot yet (issues 096, 099, 100).
func (e *Engine) foldersRefusal(ses session.Session) string {
	if ses.HarnessID != builtin.ID {
		return "So far only the built-in agent can work in more than one folder; an external agent reaches the session's folder alone."
	}
	env, err := e.environment(cmp.Or(ses.EnvironmentID, DefaultEnvironmentID))
	switch {
	case err != nil:
		return "This session's environment cannot be read, so it takes no other folder: " + err.Error()
	case env.Kind == string(environment.KindDocker):
		return "This session's commands run in a container, which so far sees the session's folder alone."
	case isSSH(env):
		return "This session works on another computer, which holds a copy of the session's folder alone."
	case env.SandboxOn():
		return "This session's commands run in a sandbox, which so far reaches the session's folder alone."
	}
	return ""
}

// folderToAdd checks path as a folder for ses and returns it as it is on disk, with its
// links resolved: a folder the agent may then write in, so the floor is checked on
// where it really is.
func (e *Engine) folderToAdd(ses session.Session, path string) (string, error) {
	path = strings.TrimSpace(path)
	if !filepath.IsAbs(path) {
		return "", fmt.Errorf("give the folder's full path, not %q", path)
	}
	switch {
	case environment.IsFile(path):
		return "", fmt.Errorf("%s is a file, not a folder", path)
	case !environment.IsDir(path):
		return "", fmt.Errorf("%s is not there", path)
	}
	folder := environment.Canonical(path)
	switch {
	case filepath.Dir(folder) == folder:
		return "", fmt.Errorf("%s is the whole disk; add a folder in it", folder)
	case sameFolder(folder, e.home):
		return "", fmt.Errorf("%s is your home folder; add a folder in it", folder)
	case inFolder(folder, e.dataDir):
		return "", fmt.Errorf("%s holds Freeloop's own data, which no agent reads or writes", folder)
	case sameFolder(folder, ses.WorkRoot()):
		return "", fmt.Errorf("%s is already the session's folder", folder)
	case inFolder(folder, ses.WorkRoot()):
		return "", fmt.Errorf("%s is inside the session's folder, which the session reaches already", folder)
	}
	for _, never := range e.broker.Policy().NeverRead() {
		if inFolder(folder, never) {
			return "", fmt.Errorf("%s is in %s, which is never read", folder, never)
		}
	}
	return folder, nil
}

// addedFolders are the folders a session reaches besides its own, for the broker and
// the guard, asked at each call: none for a session that cannot take any, and none
// when the session cannot be read, which is the tighter answer.
func (e *Engine) addedFolders(sid string) []string {
	ses, err := e.store.GetSession(context.Background(), sid)
	if err != nil || len(ses.Folders) == 0 || e.foldersRefusal(ses) != "" {
		return nil
	}
	return ses.Folders
}

// sessionFolders are a session's added folders for its agent's prompt, each saying
// whether it is a trusted project of its own, whose instruction files the agent reads.
func (e *Engine) sessionFolders(sid string) []harness.Folder {
	var out []harness.Folder
	for _, f := range e.addedFolders(sid) {
		p, err := e.store.ProjectByRoot(context.Background(), f)
		out = append(out, harness.Folder{Path: f, Trusted: err == nil && p.Trusted})
	}
	return out
}

// sameFolder reports two spellings of one folder, as the policy compares them.
func sameFolder(a, b string) bool {
	return environment.FoldPath(environment.Canonical(a)) == environment.FoldPath(environment.Canonical(b))
}

// inFolder reports p being dir or inside it, as the policy compares them.
func inFolder(p, dir string) bool {
	p, dir = environment.FoldPath(environment.Canonical(p)), environment.FoldPath(environment.Canonical(dir))
	return p == dir || strings.HasPrefix(p, strings.TrimSuffix(dir, string(filepath.Separator))+string(filepath.Separator))
}
