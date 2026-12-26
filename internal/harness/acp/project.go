package acp

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/FinanceNik/Freeloop/internal/config"
	"github.com/FinanceNik/Freeloop/internal/environment"
)

// ActsOn lists what of the project in env an agent acts on by itself, with no request
// reaching the broker (SEC-006), as paths from the project's folder: the files with hooks
// for it (HarnessPreset.RepoHooks), and what else it starts programs from or has allow its
// calls (RepoRuns). While a project that is not trusted has any, the agent does not start,
// and the trust prompt names each.
func ActsOn(env environment.Environment, preset config.HarnessPreset) (hooks, runs []string) {
	for _, place := range preset.RepoHooks {
		hooks = append(hooks, hookFiles(env.FS(), place)...)
	}
	for _, place := range preset.RepoRuns {
		runs = append(runs, present(env.FS(), place)...)
	}
	return hooks, runs
}

// untrustedProject refuses to start an agent in a project the user has not trusted while
// it would act on something of the project's by itself.
func untrustedProject(env environment.Environment, preset config.HarnessPreset) error {
	hooks, runs := ActsOn(env, preset)
	if len(hooks)+len(runs) == 0 {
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
