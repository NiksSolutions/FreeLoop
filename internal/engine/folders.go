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
	// Remembered are the folders the session's project gives its next sessions
	// (issue 097).
	Remembered []string `json:"remembered"`
	// NextStart says the session's container, made with other folders, takes these
	// when it is made again at its next start (issue 100).
	NextStart bool `json:"nextStart"`
}

// SessionFolders returns a session's added folders, whether it can take more, and
// those remembered for its project.
func (e *Engine) SessionFolders(ctx context.Context, sid string) (SessionFolders, error) {
	ses, err := e.store.GetSession(ctx, sid)
	if err != nil {
		return SessionFolders{}, err
	}
	out := SessionFolders{Folders: slices.Clone(ses.Folders), Refusal: e.foldersRefusal(ses), Remembered: []string{}}
	if p, err := e.store.GetProject(ctx, ses.ProjectID); err == nil {
		out.Remembered = p.Folders
	}
	if env, err := e.environmentOf(ses); err == nil && env.Kind == string(environment.KindDocker) {
		have, exists := "", false
		if !env.Boxed {
			have, exists = environment.ContainerFolders(ctx, containerName(sid))
		} else if f := e.sharedContainer(sid).folders.Load(); f != nil {
			have, exists = *f, true
		}
		out.NextStart = exists && have != e.containerFolders(ses.HarnessID, e.addedFolders(sid))
	}
	return out, nil
}

// RememberFolder keeps one of a session's added folders for its project's next
// sessions, or forgets it (issue 097). The list is in the app's data, on the project's
// row, never in the repository; sessions that have the folder keep it either way.
func (e *Engine) RememberFolder(ctx context.Context, sid, path string, remember bool) (SessionFolders, error) {
	ses, err := e.store.GetSession(ctx, sid)
	if err != nil {
		return SessionFolders{}, err
	}
	p, err := e.store.GetProject(ctx, ses.ProjectID)
	if err != nil {
		return SessionFolders{}, err
	}
	same := func(f string) bool { return sameFolder(f, path) }
	folders := slices.DeleteFunc(slices.Clone(p.Folders), same)
	if remember {
		i := slices.IndexFunc(ses.Folders, same)
		if i < 0 {
			return SessionFolders{}, fmt.Errorf("this session has no folder %s to remember", path)
		}
		folders = append(folders, ses.Folders[i])
	}
	if err := e.store.SetProjectFolders(ctx, p.ID, folders); err != nil {
		return SessionFolders{}, err
	}
	return e.SessionFolders(ctx, sid)
}

// rememberedFor are the folders a new session takes from its project (issue 097), each
// checked again as when it was added, and a note for each left out. A helper takes none,
// as it takes none of its parent's.
func (e *Engine) rememberedFor(ctx context.Context, ses session.Session) (folders, notes []string) {
	p, err := e.store.GetProject(ctx, ses.ProjectID)
	if err != nil || len(p.Folders) == 0 || ses.ParentID != "" {
		return nil, nil
	}
	if why := e.foldersRefusal(ses); why != "" {
		return nil, []string{"The folders remembered for this project were not added: " + why}
	}
	for _, f := range p.Folders {
		folder, err := e.folderToAdd(ses, f)
		switch {
		case err != nil:
			notes = append(notes, fmt.Sprintf("A folder remembered for this project was left out: %v.", err))
		case len(folders) < maxFolders && !slices.ContainsFunc(folders, func(g string) bool { return sameFolder(g, folder) }):
			folders = append(folders, folder)
		}
	}
	return folders, notes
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

// foldersRefusal says why a session cannot work in more than its own folder, or "".
// Any agent on this computer can, sandboxed too, and in a container (issues 096, 099,
// 100); over SSH it cannot, since the other computer holds a copy of one folder.
func (e *Engine) foldersRefusal(ses session.Session) string {
	env, err := e.environment(cmp.Or(ses.EnvironmentID, DefaultEnvironmentID))
	switch {
	case ses.Subagent:
		return "This session only shows what a subagent does, which has the folders of the session it works for; add the folder there."
	case err != nil:
		return "This session's environment cannot be read, so it takes no other folder: " + err.Error()
	case isSSH(env):
		return "This session works on another computer, which holds a synced copy of the session's folder alone; another folder is not there."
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
	case inFolder(e.home, folder):
		return "", fmt.Errorf("%s holds your home folder; add a folder in that", folder)
	case inFolder(folder, e.dataDir):
		return "", fmt.Errorf("%s holds FreeLoop's own data, which no agent reads or writes", folder)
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
	// A box has what is never read in it covered.
	if env, err := e.environmentOf(ses); err == nil && env.Kind == string(environment.KindDocker) && !env.Boxed {
		if err := e.mountable(folder); err != nil {
			return "", err
		}
	}
	return folder, nil
}

// mountable says why a container may not have folder, which it would mount whole: a
// place nothing may read is in it, such as ~/.ssh in the home folder or Freeloop's own
// data. The floor holds for the app's tools and for sandboxed commands, but a command in a
// container reads whatever is mounted (SEC-005, ENV-005).
func (e *Engine) mountable(folder string) error {
	for _, never := range e.broker.Policy().NeverRead() {
		if (environment.IsDir(never) || environment.IsFile(never)) && inFolder(never, folder) {
			return fmt.Errorf("%s holds %s, which is never read, and a container would see it; choose a folder without it, or an environment that is not Docker", folder, never)
		}
	}
	return nil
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

// folderList is addedFolders as a list to compare and show: empty, not nil, for none.
func (e *Engine) folderList(sid string) []string {
	return append([]string{}, e.addedFolders(sid)...)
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
