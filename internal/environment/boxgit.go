package environment

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"
)

// Git runs programs that a repository's settings and hooks name, on this computer too, as
// soon as somebody goes to its folder with a prompt that shows the branch. Those of the
// project's own repositories are read-only in a box. Here is what becomes of others that turn
// up while it runs (ENV-012).

// indexEvery is how often at most a repository's index is looked through.
const indexEvery = 5 * time.Second

// gitFolder is a repository in a folder the box writes: its .git, or a bare one itself.
type gitFolder struct {
	dir string
	// old says it was there when the box started, with its config and hooks read-only since,
	// and theirs that something outside the box made it since then.
	old, theirs bool
	// seen is how what decides what git runs was when last looked at, in the keeper's round.
	seen  []stamp
	round int
	// work is where its files are, "" for a bare one, and index how its index was when its
	// submodules were last looked for, at looked.
	work   string
	index  stamp
	looked time.Time
}

// parts are the folders whose files decide what git runs in g: its own, or the one its .git
// file names, and the one whose settings that one shares. bad says why they cannot be told.
func (g *gitFolder) parts() (dirs []string, bad string) {
	dir := g.dir
	fi, err := os.Lstat(dir)
	switch {
	case err != nil:
		return nil, ""
	case fi.Mode()&fs.ModeSymlink != 0:
		return nil, "a link to a repository somewhere else"
	case !fi.IsDir():
		to, ok := leads(dir, "gitdir: ")
		if !ok {
			return nil, "a file that FreeLoop cannot read as Git does"
		}
		if to == "" {
			return nil, "" // nor can git
		}
		dir = to
	}
	to, ok := leads(filepath.Join(dir, "commondir"), "")
	switch {
	case !ok:
		return nil, "a Git repository whose commondir FreeLoop cannot read as Git does"
	case to != "":
		return []string{dir, to}, ""
	}
	return []string{dir}, ""
}

// leads is the folder that the file of git's at p names after before, as git reads it. It is
// "" when p is not there or names none, and ok is false when git may read it another way.
func leads(p, before string) (dir string, ok bool) {
	text, err := readRegular(p, 4096)
	if err != nil {
		return "", errors.Is(err, fs.ErrNotExist)
	}
	name, is := strings.CutPrefix(string(text), before)
	if !is {
		return "", true
	}
	if name = strings.TrimRight(name, "\r\n"); name == "" {
		return "", true
	}
	if strings.ContainsRune(name, 0) {
		return "", false
	}
	at, ok := Opened(filepath.Dir(p), name)
	return Canonical(at), ok
}

// readRegular reads the file at p, of at most most bytes, and waits for nothing: a box may
// have put a pipe there, or a link that leads elsewhere.
func readRegular(p string, most int64) ([]byte, error) {
	f, err := openExact(p)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !fi.Mode().IsRegular() {
		return nil, fmt.Errorf("%s is not a regular file", p)
	}
	text, err := io.ReadAll(io.LimitReader(f, most+1))
	if err == nil && int64(len(text)) > most {
		err = fmt.Errorf("%s has more than %d bytes", p, most)
	}
	return text, err
}

// state is how what decides what git runs in g is.
func (g *gitFolder) state() []stamp {
	out := []stamp{asIs(g.dir)}
	dirs, _ := g.parts()
	for _, dir := range dirs {
		if g.theirs {
			hooks, _ := os.ReadDir(filepath.Join(dir, "hooks"))
			for _, h := range hooks {
				out = append(out, asIs(filepath.Join(dir, "hooks", h.Name())))
			}
		}
		for _, n := range []string{"commondir", "config", "config.worktree", "hooks"} {
			out = append(out, asIs(filepath.Join(dir, n)))
		}
		for _, n := range []string{"HEAD", "objects", "refs"} {
			out = append(out, stamp{mode: map[bool]uint64{true: 1}[Exists(filepath.Join(dir, n))]})
		}
	}
	return out
}

func (g *gitFolder) indexState() stamp {
	if g.work == "" {
		return stamp{}
	}
	return asIs(filepath.Join(g.dir, "index"))
}

// repository takes one that turned up, for look to see to.
func (k *keeper) repository(dir, work string, theirs bool) {
	i := slices.IndexFunc(k.gits, func(g *gitFolder) bool { return g.dir == dir })
	if i < 0 {
		k.gits = append(k.gits, &gitFolder{dir: dir, work: work, theirs: theirs})
	} else if g := k.gits[i]; g.theirs && !theirs {
		g.theirs, g.seen = false, nil
	}
}

// halfDone are the folders in which git keeps what it has begun in a repository and not ended,
// what that is, and the files there that have it run something when somebody continues it.
var halfDone = []struct {
	in, what string
	files    []string
}{
	{"rebase-merge", "rebase", []string{"git-rebase-todo", "strategy"}},
	{"rebase-apply", "am", []string{"apply-opt"}},
	{"sequencer", "cherry-pick", []string{"opts"}},
}

var (
	// rebaseRuns are the lines of a rebase's list that have git run a command, as git reads them.
	rebaseRuns = regexp.MustCompile(`(?m)^[ \t]*(?:exec|x)[ \t]+(.*\S)`)
	// amOptions are those that git am hands on to git apply by itself. Others have that write
	// a file anywhere.
	amOptions = regexp.MustCompile(`^(?:\s*'(?:--(?:no-)?(?:whitespace|ignore-space-change|ignore-whitespace|directory|exclude|include|reject)(?:=(?:[^']|'\\['!]')*)?|-[Cp]\d+)')*\s*$`)
	// mergeStrategies are git's own.
	mergeStrategies = []string{"ort", "recursive", "resolve", "octopus", "ours", "subtree"}
)

// begun is one of halfDone that there is: how its files were when last looked at, and what git
// runs for them, "" for what FreeLoop cannot read.
type begun struct {
	as   []stamp
	runs []string
	// knows are those the user knows of, and since is when there was first one they do not.
	knows map[string]bool
	since time.Time
}

// unfinished tells the user of a rebase and the like in g that is half done, for at least as
// long as settled, and has git run something for whoever continues it. A program in the sandbox
// can leave one for the user's own terminal, which is outside. An agent may have begun it for
// its own use, so it stays. What there is now is the user's when tells is nil.
func (k *keeper) unfinished(ctx context.Context, g *gitFolder, settled time.Duration, tells func(string)) {
	dirs, _ := g.parts()
	if len(dirs) == 0 {
		return
	}
	places := dirs[:1:1]
	// Each of its worktrees has its own.
	trees := filepath.Join(dirs[0], "worktrees")
	if all, _ := os.ReadDir(trees); len(all) > 0 && !k.readOnly(trees) {
		for _, tree := range all {
			places = append(places, filepath.Join(trees, tree.Name()))
		}
	}
	for _, place := range places {
		for _, h := range halfDone {
			at, as := filepath.Join(place, h.in), make([]stamp, len(h.files))
			for i, name := range h.files {
				as[i] = asIs(filepath.Join(at, name))
			}
			if !slices.ContainsFunc(as, func(s stamp) bool { return s != stamp{} }) {
				delete(k.half, at)
				continue
			}
			if k.readOnly(place) {
				break
			}
			if k.half == nil {
				k.half = map[string]*begun{}
			}
			if k.half[at] == nil {
				k.half[at] = &begun{knows: map[string]bool{}}
			}
			b := k.half[at]
			if !slices.Equal(as, b.as) {
				b.as, b.runs = as, k.continued(ctx, at, h.files)
				if ctx.Err() != nil {
					b.as = nil // look again next time
					return
				}
			}
			if !slices.ContainsFunc(b.runs, func(run string) bool { return !b.knows[run] }) {
				b.since = time.Time{}
				continue
			}
			if b.since.IsZero() {
				b.since = time.Now()
			}
			if time.Since(b.since) < settled {
				continue
			}
			b.since = time.Time{}
			for _, run := range b.runs {
				b.knows[run] = true
			}
			if tells == nil {
				continue
			}
			what := h.what
			if what == "am" && Exists(filepath.Join(at, "rebasing")) {
				what = "rebase"
			}
			tells("A git " + what + " is half done in this project (" + k.short(at) + "), and whoever continues it has git run what is written there: " + inWords(b.runs) +
				". In your own terminal that is outside the " + k.b.what + ", so look at it before you type git " + what + " --continue there. git " + what + " --abort runs none of it.")
		}
	}
}

// inWords are runs for the user to read, no more and no longer than they would.
func inWords(runs []string) string {
	const most = 200
	var out []string
	for _, run := range runs[:min(len(runs), keepNames)] {
		switch text := fmt.Sprintf("%.*q", most, run); {
		case run == "":
			out = append(out, "something that FreeLoop cannot read")
		case utf8.RuneCountInString(run) > most:
			out = append(out, text+" and so on")
		default:
			out = append(out, text)
		}
	}
	if more := len(runs) - len(out); more > 0 {
		return strings.Join(out, ", ") + fmt.Sprintf(" and %d more", more)
	}
	return strings.Join(out, ", ")
}

// continued is what git runs for what is in files, in one of halfDone's folders at, when
// somebody continues it: each once, and "" for what cannot be told.
func (k *keeper) continued(ctx context.Context, at string, files []string) (runs []string) {
	has := map[string]bool{}
	add := func(run string) {
		if !has[run] {
			has[run], runs = true, append(runs, run)
		}
	}
	for _, name := range files {
		text, err := readRegular(filepath.Join(at, name), keepMost)
		if err != nil {
			if !errors.Is(err, fs.ErrNotExist) {
				add("")
			}
			continue
		}
		strategy := ""
		switch name {
		case "git-rebase-todo":
			for _, m := range rebaseRuns.FindAllSubmatch(text, -1) {
				add(string(m[1]))
			}
		case "apply-opt":
			if !amOptions.Match(text) {
				add("git apply " + strings.TrimSpace(string(text)))
			}
		case "strategy":
			strategy = strings.TrimRight(string(text), "\r\n")
		case "opts":
			list, _ := k.gitCommand(ctx, "", text, "config", "--file", "-", "--no-includes", "--list", "-z")
			for entry := range strings.SplitSeq(list, "\x00") {
				if key, value, _ := strings.Cut(entry, "\n"); key == "options.strategy" {
					strategy = value
				}
			}
		}
		// Git makes a program's name of it, and with a / in it that is one in any folder.
		if strategy != "" && !slices.Contains(mergeStrategies, strategy) {
			add("git-merge-" + strategy)
		}
	}
	return runs
}

// git looks at a repository when it changed, and at the box's own once more at the end.
func (k *keeper) git(ctx context.Context, g *gitFolder) {
	k.unfinished(ctx, g, map[bool]time.Duration{false: keepSure}[k.over], k.say)
	state, first := g.state(), g.seen == nil
	changed := !slices.Equal(state, g.seen)
	// Where one of its folders became a link there is another, and it is seen where it is now.
	if g.seen = state; (changed || k.over && !g.theirs) && inPlace(g.dir) == nil {
		switch at, why := k.runs(ctx, g); {
		case why == "":
		case !g.theirs:
			k.takeOut(at, agentsDoing+" made %s, "+why)
		case !first:
			// Nobody can tell whose doing it is. In the next box it is read-only.
			k.finds(at, "while the agent was at work, "+k.short(at)+" became "+why+". If that was not you, undo it before you use Git there")
		}
	}
	// A repository in installed code is not watched, and git looks into it all the same once
	// the index names it.
	if index := g.indexState(); index != g.index && time.Since(g.looked) > indexEvery {
		g.index, g.looked = index, time.Now()
		for _, p := range k.submodules(ctx, g) {
			if !k.links[p] {
				k.links[p] = true
				k.repository(filepath.Join(p, ".git"), p, false)
			}
		}
	}
}

// readOnly reports what the box has read-only, which the innermost mount says: a worktree's own
// part of the repository, which it writes, is in a folder that is read-only.
func (k *keeper) readOnly(p string) (is bool) {
	in := ""
	for _, r := range k.roots {
		if within(p, r.at) && len(r.at) > len(in) {
			in = r.at
		}
	}
	for _, m := range k.kept {
		if m.is != nil && within(p, m.at) && len(m.at) > len(in) {
			in, is = m.at, !m.write
		}
	}
	return is
}

// runs says why git would run a program for what the box made of g, "" for no reason, and
// what to take away so that it does not.
func (k *keeper) runs(ctx context.Context, g *gitFolder) (at, why string) {
	in := func(name string) string { return filepath.Join(g.dir, name) }
	if g.old {
		// What was there is read-only and seen to by itself, so the rest is the box's.
		has := func(name string) bool { return !k.readOnly(in(name)) && !k.isMount(in(name)) }
		if has("commondir") && Exists(in("commondir")) {
			return in("commondir"), "which has git take this repository's settings from elsewhere"
		}
		for _, name := range []string{"config", "config.worktree"} {
			if !has(name) {
				continue
			}
			if s := k.gitSettings(ctx, g.dir, name); s != "" {
				return in(name), "with settings that can have git run a program (" + s + ")"
			}
		}
		if hook := aHook(in("hooks")); hook != "" && has("hooks") {
			return in("hooks"), "with " + hook
		}
		return "", ""
	}
	at = g.dir
	if g.work == "" {
		// Without its HEAD it is a folder like any other, which the project itself may be.
		at = in("HEAD")
		if !LooksBare(g.dir) {
			return "", "" // a file named HEAD
		}
	}
	dirs, bad := g.parts()
	if bad != "" {
		return at, bad
	}
	for _, dir := range dirs {
		if !k.writable(dir) {
			continue // the user's own
		}
		// What is read-only is as well.
		has := func(name string) bool { return !k.readOnly(filepath.Join(dir, name)) }
		for _, name := range []string{"commondir", "config", "config.worktree", "hooks"} {
			if fi, err := os.Lstat(filepath.Join(dir, name)); has(name) && err == nil && fi.Mode()&fs.ModeSymlink != 0 {
				return at, "a Git repository whose " + name + " is a link"
			}
		}
		for _, name := range []string{"config", "config.worktree"} {
			if !has(name) {
				continue
			}
			if s := k.gitSettings(ctx, dir, name); s != "" {
				return at, "a Git repository with settings that can have git run a program (" + s + ")"
			}
		}
		if hook := aHook(filepath.Join(dir, "hooks")); hook != "" && has("hooks") {
			return at, "a Git repository with " + hook
		}
	}
	return "", ""
}

// aHook is one in the folder dir that git would run, "" for none.
func aHook(dir string) string {
	hooks, err := os.ReadDir(dir)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return "hooks that FreeLoop cannot read"
	}
	for _, h := range hooks {
		if !strings.HasSuffix(h.Name(), ".sample") {
			return "the hook " + h.Name()
		}
	}
	return ""
}

// writable reports a path in a folder the box writes.
func (k *keeper) writable(p string) bool {
	return slices.ContainsFunc(k.roots, func(r boxMount) bool { return within(p, r.at) })
}

// gitCommand runs git for its output, on this computer and so that it runs nothing itself.
func (k *keeper) gitCommand(ctx context.Context, cwd string, stdin []byte, args ...string) (string, bool) {
	return k.d.host.harmlessGit(ctx, cwd, stdin, args...)
}

func (l *Local) harmlessGit(ctx context.Context, cwd string, stdin []byte, args ...string) (string, bool) {
	res, err := l.Exec(ctx, ExecSpec{
		Argv:  append([]string{"git", "--no-optional-locks", "-c", "core.fsmonitor=false", "-c", "core.hooksPath=" + os.DevNull}, args...),
		Env:   map[string]string{"GIT_TERMINAL_PROMPT": "0", "GIT_CONFIG_NOSYSTEM": "1", "GIT_NO_LAZY_FETCH": "1", "GIT_ALLOW_PROTOCOL": ""},
		Stdin: stdin, Cwd: cwd, Timeout: time.Minute, SeparateStderr: true, MaxOutput: 256 << 20, OutsideSandbox: true,
	})
	return res.Output, err == nil && res.ExitCode == 0 && !res.TimedOut
}

// gitSettings returns a setting in the git config name of the git folder dir that is not
// known to be harmless, or that it cannot be read, and "" for none.
func (k *keeper) gitSettings(ctx context.Context, dir, name string) string {
	text, err := readRegular(filepath.Join(dir, name), keepMost)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return ""
	case err != nil:
		return unread.name
	}
	for _, s := range k.unsafe(ctx, dir, text) {
		return s.name
	}
	return ""
}

// setting is one of a git config, by the name the user reads.
type setting struct{ name, value string }

var unread = setting{name: "FreeLoop cannot read them"}

// unsafe are the settings in text, a git config of the git folder dir, that are not known to
// be harmless.
func (k *keeper) unsafe(ctx context.Context, dir string, text []byte) (out []setting) {
	list, ok := k.gitCommand(ctx, "", text, "config", "--file", "-", "--no-includes", "--list", "-z")
	if !ok {
		if ctx.Err() != nil {
			return nil
		}
		return []setting{unread}
	}
	for entry := range strings.SplitSeq(list, "\x00") {
		key, value, _ := strings.Cut(entry, "\n")
		switch {
		case key == "" || gitLFS[key+"="+value]:
		case key == "core.worktree":
			// Git would write a checkout there.
			if at, ok := Opened(dir, value); !ok || !k.aFolderOfFiles(Canonical(at)) {
				out = append(out, setting{key + ", which leads out of its own folder", value})
			}
		case !gitHarmless.MatchString(key), strings.HasSuffix(key, "url") && gitHelper.MatchString(value):
			out = append(out, setting{key, value})
		}
	}
	return out
}

// aFolderOfFiles reports a place in the project for a repository's files: nothing that is
// read-only for the box is in it, and nothing of a repository's own.
func (k *keeper) aFolderOfFiles(p string) bool {
	return k.writable(p) && !slices.ContainsFunc(k.kept, func(m *keptMount) bool { return !m.write && (within(p, m.at) || within(m.at, p)) }) &&
		!slices.ContainsFunc(strings.Split(filepath.ToSlash(p), "/"), func(part string) bool { return FoldPath(part) == ".git" })
}

// submodules are the folders g's index has as repositories of their own.
func (k *keeper) submodules(ctx context.Context, g *gitFolder) []string {
	if g.work == "" || !Exists(filepath.Join(g.dir, "index")) {
		return nil
	}
	return k.d.host.submodules(ctx, g.work)
}

// submodules are the folders that the index of the repository in work has as repositories of
// their own.
func (l *Local) submodules(ctx context.Context, work string) (paths []string) {
	out, _ := l.harmlessGit(ctx, work, nil, "ls-files", "-s", "-z")
	for entry := range strings.SplitSeq(out, "\x00") {
		if strings.HasPrefix(entry, "160000 ") {
			if _, p, ok := strings.Cut(entry, "\t"); ok {
				paths = append(paths, filepath.Join(work, filepath.FromSlash(p)))
			}
		}
	}
	return paths
}

// submoduleGits are the .git of the submodules of the repository in work, and of theirs. One
// may be in a folder of installed code, such as vendor, which is not looked through for what
// to keep, and git goes by it from the project's own folder all the same.
func (l *Local) submoduleGits(ctx context.Context, work string) (gits []string) {
	todo := l.submodules(ctx, work)
	for i := 0; i < len(todo) && i < maxBoxMounts; i++ {
		if git := filepath.Join(todo[i], ".git"); Exists(git) {
			gits = append(gits, git)
			todo = append(todo, l.submodules(ctx, todo[i])...)
		}
	}
	return gits
}

// gitHarmless are the settings that say how a repository is kept and shown, or where it is
// from. Git runs programs for many others, and more with every version, so what is not here
// counts as one of those.
var gitHarmless = regexp.MustCompile(`^(` + strings.Join([]string{
	`core\.(repositoryformatversion|filemode|bare|logallrefupdates|ignorecase|precomposeunicode|symlinks|autocrlf|eol|safecrlf|longpaths|quotepath|abbrev|untrackedcache|preloadindex|compression|loosecompression|bigfilethreshold|sharedrepository|sparsecheckout|sparsecheckoutcone|trustctime|checkstat|protecthfs|protectntfs|commitgraph|multipackindex|whitespace|splitindex|fscache|hidedotfiles|createobject)`,
	`extensions\.[^.]+`,
	`remote\..+\.(url|pushurl|fetch|push|tagopt|mirror|prune|prunetags|promisor|partialclonefilter|skipdefaultupdate|skipfetchall|followremotehead|gh-resolved)`, `remote\.(pushdefault|pushremote)`,
	`branch\..+`,
	`(user|author|committer)\.[^.]+`,
	`color\..+`, `(advice|column|status|log|pull|push|fetch|rebase|index|pack|feature|tag|commit|stash|rerere|blame|checkout|clone|apply|am|notes|checkout|versionsort|format)\.[^.]+`,
	`init\.(defaultbranch|defaultobjectformat|defaultrefformat)`,
	`gc\.(auto|autodetach|autopacklimit|bigpackthreshold|cruftpacks|packrefs|pruneexpire|reflogexpire|reflogexpireunreachable|worktreepruneexpire|writecommitgraph)`,
	`maintenance\.(auto|strategy)`, `maintenance\..+\.(auto|enabled|schedule)`,
	`submodule\.[^.]+`, `submodule\..+\.(url|active|branch|path|ignore|fetchrecursesubmodules|shallow)`,
	`diff\.(algorithm|autorefreshindex|colormoved|colormovedws|context|dirstat|guitool|ignoresubmodules|indentheuristic|interhunkcontext|mnemonicprefix|noprefix|relative|renamelimit|renames|statgraphwidth|submodule|suppressblankempty|tool|wordregex|wserrorhighlight)`,
	`merge\.(autoedit|autostash|branchdesc|conflictstyle|defaulttoupstream|directoryrenames|ff|guitool|log|renamelimit|renames|renormalize|stat|suppressdest|tool|verbosity|verifysignatures)`,
	`http\.(followredirects|lowspeedlimit|lowspeedtime|maxrequests|postbuffer|version)`,
	`lfs\.(repositoryformatversion|url|pushurl|fetchinclude|fetchexclude|concurrenttransfers|allowincompletepush)`, `lfs\..+\.(access|locksverify)`,
	`filter\.lfs\.required`,
}, `|`) + `)$`)

// gitHelper is an address that git starts a program of that name for, as ext::sh -c … .
var gitHelper = regexp.MustCompile(`^[A-Za-z0-9+.-]+::`)

// gitLFS are the programs git-lfs install names, as it names them.
var gitLFS = map[string]bool{
	"filter.lfs.clean=git-lfs clean -- %f": true, "filter.lfs.smudge=git-lfs smudge -- %f": true, "filter.lfs.process=git-lfs filter-process": true,
	"filter.lfs.smudge=git-lfs smudge --skip -- %f": true, "filter.lfs.process=git-lfs filter-process --skip": true,
}
