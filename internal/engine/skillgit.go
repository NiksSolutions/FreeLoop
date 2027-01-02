package engine

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	neturl "net/url"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/FinanceNik/Freeloop/internal/config"
	"github.com/FinanceNik/Freeloop/internal/netguard"
)

// Skills from git (SKL-006): a repository URL, optionally with #ref (a
// branch, tag or commit), is a skill source like a folder. It is cloned
// into a temporary folder in the data folder, pinned to the commit the ref
// names, read, and removed; the commit is recorded with the skill, so
// "check for updates" compares the ref's latest commit with it and shows
// the diff, and each install keeps the version it replaced for a rollback.

// maxSkillDiff caps the text diff a preview shows.
const maxSkillDiff = 32 << 10

// gitSource is a skill repository, the ref and commit it was read at, and the
// folder in it the skills are read from, when that is not its top.
type gitSource struct {
	URL, Ref, Commit, Dir string
}

// parseGitSource recognises a git URL, with an optional #ref or #ref:folder (git's
// own way of naming a path at a commit), and the address of a folder or file as
// GitHub and GitLab show it in a browser, which is what a reader of a skill copies.
func parseGitSource(src string) (gitSource, bool) {
	url, frag, _ := strings.Cut(strings.TrimSpace(src), "#")
	ref, dir, _ := strings.Cut(frag, ":")
	for _, p := range []string{"https://", "http://", "ssh://", "git://", "file://", "git@"} {
		if strings.HasPrefix(url, p) {
			g := gitSource{URL: url}
			// A token in the address would be written beside the skill, where a
			// sandboxed command can read it. Git's own credentials handle sign-in.
			if p == "https://" || p == "http://" {
				u, err := neturl.Parse(url)
				if err != nil || u.User != nil {
					return gitSource{}, false
				}
				g = webSource(u)
			}
			g.Ref = cmp.Or(ref, g.Ref)
			if dir != "" {
				g.Dir = dir
			}
			if g.Dir = strings.Trim(path.Clean("/"+g.Dir), "/"); g.Dir == "." {
				g.Dir = ""
			}
			return g, true
		}
	}
	return gitSource{}, false
}

// webSource takes a page's address apart: github.com/owner/repo/tree/ref/folder and
// its blob/ref/file, and GitLab's the same after /-/. The ref is taken to be one
// word, so a branch with a slash in its name needs the #ref:folder form. Any other
// address is the repository's own.
func webSource(u *neturl.URL) gitSource {
	parts := strings.Split(strings.Trim(u.Path, "/"), "/")
	at := -1
	if strings.EqualFold(u.Host, "github.com") || strings.EqualFold(u.Host, "www.github.com") {
		at = 2
	} else if i := slices.Index(parts, "-"); i >= 2 {
		parts, at = slices.Delete(parts, i, i+1), i
	}
	if at < 2 || len(parts) < at+2 || (parts[at] != "tree" && parts[at] != "blob") {
		return gitSource{URL: strings.TrimRight(u.Scheme+"://"+u.Host+u.Path, "/")}
	}
	dir := path.Join(parts[at+2:]...)
	if parts[at] == "blob" {
		dir = path.Dir(dir)
	}
	return gitSource{URL: u.Scheme + "://" + u.Host + "/" + path.Join(parts[:at]...), Ref: parts[at+1], Dir: dir}
}

// gitProtocols are the transports a skill repository may use; no others,
// so a URL cannot make git run a helper program.
var gitProtocols = []string{"-c", "protocol.allow=never", "-c", "protocol.https.allow=always", "-c", "protocol.http.allow=always",
	"-c", "protocol.ssh.allow=always", "-c", "protocol.git.allow=always", "-c", "protocol.file.allow=always"}

// readGit clones a skill repository at its ref and reads its skills.
func (e *Engine) readGit(g gitSource) ([]bundle, error) {
	if netguard.LocalOnly() && !strings.HasPrefix(g.URL, "file://") {
		return nil, errors.New("local-only mode is on, so skills cannot be fetched from a remote repository")
	}
	dir, err := config.NewSkillClone(e.dataDir)
	if err != nil {
		return nil, err
	}
	defer config.RemoveSkillClone(e.dataDir, dir)
	env, err := e.localEnv(filepath.Dir(dir), nil)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	clone := append(append([]string{}, gitProtocols...), "clone", "--quiet", "--no-checkout", "--", g.URL, dir)
	if res, err := gitRunOver(ctx, env, 4*time.Minute, "https:http:ssh:git:file", clone...); err != nil || res.ExitCode != 0 {
		return nil, fmt.Errorf("clone %s: %s", g.URL, cmp.Or(lastLine(res.Output), fmt.Sprint(err)))
	}
	ref := cmp.Or(g.Ref, "HEAD")
	commit, err := gitOK(ctx, env, "-C", dir, "rev-parse", "--verify", "--quiet", ref+"^{commit}")
	if err != nil {
		if commit, err = gitOK(ctx, env, "-C", dir, "rev-parse", "--verify", "--quiet", "origin/"+ref+"^{commit}"); err != nil {
			return nil, fmt.Errorf("the repository has no branch, tag or commit %q", g.Ref)
		}
	}
	g.Commit = strings.TrimSpace(commit)
	if _, err := gitWrite(ctx, env, "-C", dir, "reset", "--quiet", "--hard", g.Commit); err != nil {
		return nil, fmt.Errorf("check out %s: %w", g.Commit, err)
	}
	ro, err := readOnlyEnv(dir)
	if err != nil {
		return nil, err
	}
	read := func(folder string) ([]bundle, error) {
		files := map[string][]byte{}
		if err := collect(ro.FS(), cmp.Or(folder, "."), files); err != nil {
			if folder != "" && !errors.Is(err, errSourceLimit) {
				return nil, fmt.Errorf("the repository has no folder %s at %s", folder, ref)
			}
			return nil, err
		}
		if folder == "" {
			return group(files, g.URL)
		}
		// As group reads them: named from the folder, not from the repository's top.
		inside := make(map[string][]byte, len(files))
		for p, b := range files {
			inside[strings.TrimPrefix(p, folder+"/")] = b
		}
		return group(inside, folder)
	}
	bundles, err := read(g.Dir)
	if err != nil && g.Dir == "" {
		// Many repositories keep their skills in a folder named skills.
		if inSkills, err2 := read("skills"); err2 == nil {
			bundles, err, g.Dir = inSkills, nil, "skills"
		}
	}
	if err != nil {
		return nil, err
	}
	for i := range bundles {
		bundles[i].git = &g
		bundles[i].cand.Source = fmt.Sprintf("%s at %.12s", g.URL, g.Commit)
	}
	return bundles, nil
}

func lastLine(s string) string {
	lines := strings.Split(strings.TrimSpace(s), "\n")
	return strings.TrimSpace(lines[len(lines)-1])
}

// installedFromGit returns where a store skill came from, when that is a
// git repository.
func (e *Engine) installedFromGit(name string) (gitSource, error) {
	prov, ok := config.ReadSkillProvenance(e.dataDir, name)
	if !ok || prov.Commit == "" {
		return gitSource{}, fmt.Errorf("%s was not installed from a git repository", name)
	}
	return gitSource{URL: prov.Source, Ref: prov.Ref, Commit: prov.Commit, Dir: prov.Dir}, nil
}

// CheckSkillUpdate reads a git-installed skill's ref again and compares it
// with the installed copy; the candidate's status is same when nothing
// changed, else changed with the files and diff.
func (e *Engine) CheckSkillUpdate(ctx context.Context, name string) (SkillCandidate, error) {
	g, err := e.installedFromGit(name)
	if err != nil {
		return SkillCandidate{}, err
	}
	cands, err := e.PreviewSkills(ctx, gitSourceString(g))
	if err != nil {
		return SkillCandidate{}, err
	}
	for _, c := range cands {
		if c.Name == name {
			return c, nil
		}
	}
	return SkillCandidate{}, fmt.Errorf("the repository no longer has a skill named %s", name)
}

// UpdateSkill installs the latest commit of a git-installed skill's ref, if its
// files are still those CheckSkillUpdate showed with seen, their Digest; the
// version it replaces is kept for RollbackSkill.
func (e *Engine) UpdateSkill(ctx context.Context, name, seen string) error {
	g, err := e.installedFromGit(name)
	if err != nil {
		return err
	}
	_, err = e.InstallSkills(ctx, gitSourceString(g), map[string]string{name: seen})
	return err
}

// RollbackSkill puts back the version of a store skill its last install
// replaced; doing it again undoes it.
func (e *Engine) RollbackSkill(name string) error {
	if err := config.RollbackSkill(e.dataDir, name); err != nil {
		return err
	}
	e.forgetSkills()
	return nil
}

func gitSourceString(g gitSource) string {
	if g.Dir != "" {
		return g.URL + "#" + g.Ref + ":" + g.Dir
	}
	if g.Ref == "" {
		return g.URL
	}
	return g.URL + "#" + g.Ref
}
