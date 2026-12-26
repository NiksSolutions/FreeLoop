package acp

import (
	"encoding/json"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/FinanceNik/Freeloop/internal/config"
	"github.com/FinanceNik/Freeloop/internal/environment"
)

// ActsOn lists what of the project in env an agent acts on by itself, with no request
// reaching the broker (SEC-006), as paths from the project's folder: the files with hooks
// for it (HarnessPreset.RepoHooks), and what else it starts programs from or has allow its
// calls (RepoRuns). The trust prompt names each, and while a project that is not trusted
// has any, the agent does not start or leaves them alone (untrustedProject).
func ActsOn(env environment.Environment, preset config.HarnessPreset) (hooks, runs []string) {
	above := foldersAbove(env)
	each := func(places []string, found func(environment.FileSystem, string) []string) (out []string) {
		for _, place := range places {
			in, up := strings.CutPrefix(place, "../")
			if !up {
				out = append(out, found(env.FS(), place)...)
				continue
			}
			for _, dir := range above {
				out = append(out, found(env.FS(), dir+"/"+in)...)
			}
		}
		return out
	}
	return each(preset.RepoHooks, hookFiles), each(preset.RepoRuns, present)
}

// foldersAbove lists the folders above the project's that can hold something for it, the
// nearest first, as paths from the project's folder: those up to the top of the Git
// repository the project is in, or without one all of them. The user's home folder and
// what holds it are not a project's, whose files there are the user's own. A container
// sees the project's folder and none above it.
func foldersAbove(env environment.Environment) []string {
	if env.Kind() != environment.KindLocal {
		return nil
	}
	home, err := os.UserHomeDir()
	if err == nil {
		home = environment.Canonical(home)
	}
	var out []string
	for dir, rel := env.Root(), "."; !repositoryTop(env.FS(), rel); {
		up := filepath.Dir(dir)
		if up == dir || err == nil && environment.LexicallyWithin(up, home) {
			break
		}
		dir, rel = up, path.Join(rel, "..")
		out = append(out, rel)
	}
	return out
}

// repositoryTop reports whether dir is the top of a Git repository's checkout, by what git
// itself looks for there: a .git folder with a HEAD, or a file that names one, as in a
// worktree and a submodule. Git, and the agents that ask it, look past any other .git.
func repositoryTop(fsys environment.FileSystem, dir string) bool {
	git := dir + "/.git"
	if b, err := fsys.ReadFile(git); err == nil {
		to, ok := strings.CutPrefix(strings.TrimSpace(string(b)), "gitdir:")
		if !ok {
			return false
		}
		if git = strings.TrimSpace(to); !filepath.IsAbs(git) {
			git = dir + "/" + git
		}
	}
	_, err := fsys.Stat(git + "/HEAD")
	return err == nil
}

// untrustedProject refuses to start an agent in a project the user has not trusted while
// it would act on something of the project's by itself. One the app can tell to leave the
// project's settings alone starts, and is told so (sessionMeta).
func untrustedProject(env environment.Environment, preset config.HarnessPreset) error {
	hooks, runs := ActsOn(env, preset)
	if len(hooks)+len(runs) == 0 || preset.LeavesProject() {
		return nil
	}
	return fmt.Errorf("%s would run what this project sets up for it, without asking you: %s. Trust the project to let it, or remove them", preset.Name, strings.Join(append(hooks, runs...), ", "))
}

// hookFiles lists the files with hooks at place: each JSON file in it when it is a folder,
// and itself when it is a settings file whose "hooks" key holds any. One that is there but
// cannot be read here, too large or not readable, may still be one the agent reads, so it
// counts as one with hooks; only one that is not there counts as none.
func hookFiles(fsys environment.FileSystem, place string) []string {
	if entries, err := fsys.ReadDir(place); err == nil {
		var out []string
		for _, e := range entries {
			if !e.IsDir && strings.HasSuffix(e.Name, ".json") {
				out = append(out, place+"/"+e.Name)
			}
		}
		return out
	}
	b, err := fsys.ReadFile(place)
	if environment.Missing(err) {
		return nil
	}
	if err != nil {
		return []string{place}
	}
	var settings struct {
		Hooks json.RawMessage `json:"hooks"`
	}
	// A file it cannot read may still be one the agent reads.
	if json.Unmarshal(b, &settings) != nil || !slices.Contains([]string{"", "null", "{}", "[]"}, strings.Join(strings.Fields(string(settings.Hooks)), "")) {
		return []string{place}
	}
	return nil
}

// present lists what is at place, whatever is in it: place itself, or for one that ends in
// /* each folder in the one before, a link to a folder included. What cannot be looked at
// here, such as a link that leads out of the project, may still be what the agent looks
// for, so it counts; only what is not there does not.
func present(fsys environment.FileSystem, place string) []string {
	dir, each := strings.CutSuffix(place, "/*")
	if !each {
		if _, err := fsys.Stat(place); environment.Missing(err) {
			return nil
		}
		return []string{place}
	}
	entries, err := fsys.ReadDir(dir)
	if err != nil {
		if st, serr := fsys.Stat(dir); environment.Missing(serr) || serr == nil && !st.IsDir {
			return nil
		}
		return []string{dir}
	}
	var out []string
	for _, e := range entries {
		name := dir + "/" + e.Name
		if !e.IsDir {
			// A link is listed as itself, not as the folder it leads to.
			if st, err := fsys.Stat(name); environment.Missing(err) || err == nil && !st.IsDir {
				continue
			}
		}
		out = append(out, name)
	}
	return out
}
