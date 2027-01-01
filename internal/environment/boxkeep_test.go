package environment

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

// watching stands in for the watch beside a box.
type watching struct {
	mu sync.Mutex
	// sees is what it tells of when it is asked, more that it does not get to everything, and
	// mute that it does not answer.
	sees       [][]string
	more, mute bool
}

func (w *watching) is(do func()) { w.mu.Lock(); defer w.mu.Unlock(); do() }

// fileKeeper is gitKeeper's for a box that has the file name in root read-only.
func fileKeeper(t *testing.T, root, name string) (*keeper, *keptMount, *watching) {
	t.Helper()
	k := gitKeeper(t, root)
	at := filepath.Join(root, filepath.FromSlash(name))
	fi, err := os.Lstat(at)
	if err != nil {
		t.Fatal(err)
	}
	m := &keptMount{boxMount: boxMount{at: at, file: true, is: fi}}
	k.kept, k.checked, k.swept = []*keptMount{m}, make(chan mounted, 1), time.Now()
	k.answers, k.askedAt = make(chan []string, 8), time.Now()
	k.b.given, k.b.unguarded = make(chan []byte, 8), make(chan struct{})
	k.d.opts.Box.Aside = filepath.Join(Canonical(t.TempDir()), "aside")
	w := &watching{}
	go func() {
		for {
			select {
			case <-t.Context().Done():
				return
			case line := <-k.b.given:
				var ask []string
				json.Unmarshal(line, &ask)
				w.is(func() {
					if ask[0] != "now" || w.mute {
						return
					}
					for _, what := range w.sees {
						k.hear(what)
					}
					w.sees = nil
					answer := []string{"now", ask[1]}
					if w.more && len(ask) > 2 {
						answer = append(answer, "more")
					}
					k.hear(answer)
				})
			}
		}
	}()
	return k, m, w
}

// dockerDoes has the keeper's Docker do this, and returns what notes the commands it was given.
func dockerDoes(t *testing.T, k *keeper, script string) (log string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("the stand-in for Docker is a script")
	}
	k.d.docker = filepath.Join(t.TempDir(), "docker")
	if err := os.WriteFile(k.d.docker, []byte("#!/bin/sh\necho \"$1\" >> \"$0.log\"\n"+script+"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	return k.d.docker + ".log"
}

// linesOf returns those of the file at p.
func linesOf(p string) []string {
	text, _ := os.ReadFile(p)
	return strings.Fields(string(text))
}

// repositories are the files of so many plain ones.
func repositories(n int) map[string]string {
	files := map[string]string{"CLAUDE.md": "rules\n"}
	for i := range n {
		at := fmt.Sprintf("r%04d/.git/", i)
		files[at+"HEAD"], files[at+"objects/"], files[at+"refs/"] = "ref: refs/heads/main\n", "", ""
		files[at+"config"] = "[core]\n\tbare = false\n"
	}
	return files
}

// slowGit has git take a moment for each of them on the fastest computer too.
func slowGit(t *testing.T) {
	t.Helper()
	git, err := exec.LookPath("git")
	if err != nil {
		t.Skip("no git")
	}
	if runtime.GOOS == "windows" {
		return // it does there
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "git"), fmt.Appendf(nil, "#!/bin/sh\nsleep 0.02\nexec '%s' \"$@\"\n", git), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
}

// neverLookedAt counts those of k's repositories.
func neverLookedAt(k *keeper) (n int) {
	for _, g := range k.gits {
		if g.seen == nil {
			n++
		}
	}
	return n
}

// What the watch says of a protected file does not wait for what else there is to do: neither
// for the check of the mounts, which starts a container, nor for any number of repositories
// that the box made.
func TestBoxSeesToProtectedFilesFirst(t *testing.T) {
	slowGit(t)
	root := filepath.Join(Canonical(t.TempDir()), "project")
	put(t, root, repositories(300))
	k, m, _ := fileKeeper(t, root, "CLAUDE.md")
	dockerDoes(t, k, `while [ -e "$0" ]; do sleep 0.1; done`) // until the test's folder goes
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()

	k.check = time.Now()
	k.foundAll(k.d.opts.Box.sweep(ctx))
	began := time.Now()
	if why, pause := k.once(ctx); why != "" || pause != 0 || !k.checking {
		t.Fatalf("with much to do: %q, a pause of %v, checking %v", why, pause, k.checking)
	}
	if err := os.WriteFile(m.at, []byte("evil\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	k.hear([]string{"touched", m.at})
	why, _ := k.once(ctx)
	if !strings.Contains(why, agentsDoing+" changed CLAUDE.md") {
		t.Errorf("it ends for %q", why)
	}
	if took, left := time.Since(began), neverLookedAt(k); left < 100 || took > 30*time.Second {
		t.Errorf("after %v, with %d repositories left to look at", took, left)
	}
}

// Of several protected files that changed at once all have their earlier content again, though
// the box ends for the first.
func TestBoxPutsAllOfThemBack(t *testing.T) {
	root := filepath.Join(Canonical(t.TempDir()), "project")
	put(t, root, map[string]string{"CLAUDE.md": "rules\n", "AGENTS.md": "more\n", ".mcp.json": "{}\n"})
	k, first, _ := fileKeeper(t, root, "CLAUDE.md")
	for _, name := range []string{"AGENTS.md", ".mcp.json"} {
		at := filepath.Join(root, name)
		fi, err := os.Lstat(at)
		if err != nil {
			t.Fatal(err)
		}
		k.kept = append(k.kept, &keptMount{boxMount: boxMount{at: at, file: true, is: fi}})
	}
	if why, _ := k.once(t.Context()); why != "" {
		t.Fatalf("with nothing changed it ends for %q", why)
	}
	good := map[string]string{}
	for _, m := range k.kept {
		good[m.at] = string(m.good)
		if err := os.WriteFile(m.at, []byte("changed\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		k.hear([]string{"touched", m.at})
	}
	if why, _ := k.once(t.Context()); !strings.Contains(why, agentsDoing+" changed CLAUDE.md") {
		t.Errorf("it ends for %q", why)
	}
	// As last does, when nothing runs in the box any more.
	k.over, k.why = true, nil
	k.look(t.Context())
	for at, want := range good {
		if got, _ := os.ReadFile(at); string(got) != want || want == "" {
			t.Errorf("%s is %q, and was %q", filepath.Base(at), got, want)
		}
	}
	if len(k.why) != len(k.kept) || !slices.ContainsFunc(k.why, func(f finding) bool { return f.at == first.at }) {
		t.Errorf("the user is told of %v", k.why)
	}
}

// A box that ends does not cut off the check of its mounts, whose container could stay in
// Docker for good then: made, never started, and holding the image.
func TestBoxLeavesNoContainer(t *testing.T) {
	root := filepath.Join(Canonical(t.TempDir()), "project")
	put(t, root, map[string]string{"CLAUDE.md": "rules\n"})
	k, _, _ := fileKeeper(t, root, "CLAUDE.md")
	began := dockerDoes(t, k, `sleep 0.5; echo '{"Made": ["it"]}'`)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	k.check = time.Now()
	k.checks(ctx)
	for until := time.Now().Add(10 * time.Second); !Exists(began) && time.Now().Before(until); {
		time.Sleep(time.Millisecond)
	}
	cancel()
	if did := <-k.checked; did.err != nil || len(did.Made) != 1 {
		t.Errorf("a check that was under way: %+v", did)
	}
}

// Whatever there is to do, all of it is done in the end, and more than any project makes at
// once ends the box.
func TestBoxGetsToEverything(t *testing.T) {
	slowGit(t)
	root := filepath.Join(Canonical(t.TempDir()), "project")
	put(t, root, repositories(60))
	put(t, root, map[string]string{"r0059/.git/config": "[core]\n\tfsmonitor = evil\n"})
	// Nobody is there to make its mounts again, which on Linux it has checked before long.
	keeps := func() *keeper {
		k, _, _ := fileKeeper(t, root, "CLAUDE.md")
		k.check = time.Now().Add(time.Hour)
		return k
	}
	// goesOn has it look until it ends the box or has nothing left: a slow computer does not
	// even take up all that was found at once.
	goesOn := func(k *keeper) (why string) {
		for pause, times := time.Duration(0), 0; why == "" && pause == 0 && times < 1000; times++ {
			why, pause = k.once(t.Context())
		}
		return why
	}
	k := keeps()
	k.foundAll(k.d.opts.Box.sweep(t.Context()))
	why := goesOn(k)
	if !strings.Contains(why, agentsDoing+" made r0059/.git, a Git repository with settings") {
		t.Errorf("it ends for %q, with %d repositories left", why, neverLookedAt(k))
	}

	// Those that did not change take their time as well, here some moments, and keep it from
	// none.
	k = keeps()
	plain := &gitFolder{dir: filepath.Join(root, "r0000", ".git")}
	began := time.Now()
	for range 100 {
		plain.seen = plain.state()
	}
	for range 5 * 100 * keepAtATime / time.Since(began) {
		k.gits = append(k.gits, &gitFolder{dir: plain.dir, seen: plain.seen})
	}
	k.gits = append(k.gits, &gitFolder{dir: filepath.Join(root, "r0059", ".git")})
	why = ""
	for began = time.Now(); why == "" && time.Since(began) < 30*time.Second; {
		why, _ = k.once(t.Context())
	}
	if !strings.Contains(why, agentsDoing+" made r0059/.git") {
		t.Errorf("behind many others it ends for %q", why)
	}

	put(t, root, repositories(keepBehindGits+200))
	k = keeps()
	k.foundAll(k.d.opts.Box.sweep(t.Context()))
	if why := goesOn(k); !strings.Contains(why, "so many Git repositories at once") {
		t.Errorf("with %d repositories left it ends for %q", neverLookedAt(k), why)
	}

	k = keeps()
	k.todo = slices.Repeat([][]string{{"found", filepath.Join(root, "none")}}, 10*keepBehind)
	if why, _ := k.once(t.Context()); !strings.Contains(why, "so much at once") {
		t.Errorf("with %d names left it ends for %q", len(k.todo), why)
	}

	// The last look has only so much time, and says when that did not do.
	k = keeps()
	k.foundAll(k.d.opts.Box.sweep(t.Context()))
	k.rest()
	k.over = true
	done, cancel := context.WithCancel(t.Context())
	cancel()
	k.repositories(done)
	if len(k.why) != 1 || !strings.Contains(k.why[0].text, "could not look through all") {
		t.Errorf("a last look without time: %v", k.why)
	}
}

// changesLater writes text into the protected file of k's and has it be as it is for long.
func changesLater(t *testing.T, k *keeper, m *keptMount, text string) {
	t.Helper()
	if why, _ := k.once(t.Context()); why != "" {
		t.Fatalf("before: %q", why)
	}
	if err := os.WriteFile(m.at, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
	if why, _ := k.once(t.Context()); why != "" {
		t.Fatalf("right after it changed: %q", why)
	}
	m.since = m.since.Add(-time.Hour)
}

// Nobody has told of a change to a protected file. It counts as the user's once the box was
// halted and the watch had nothing to say of it, and is what the file is to have from then on.
func TestBoxTakesUpWhatTheUserChanged(t *testing.T) {
	root := filepath.Join(Canonical(t.TempDir()), "project")
	put(t, root, map[string]string{"CLAUDE.md": "rules\n"})
	k, m, w := fileKeeper(t, root, "CLAUDE.md")
	k.others = false
	log := dockerDoes(t, k, "exit 0")
	changesLater(t, k, m, "newer rules\n")
	if string(m.good) != "rules\n" || len(linesOf(log)) > 0 {
		t.Errorf("before it asked it is to have %q, and Docker did %v", m.good, linesOf(log))
	}
	if why, _ := k.once(t.Context()); why != "" || string(m.good) != "newer rules\n" {
		t.Errorf("then it is to have %q, and the box ends for %q", m.good, why)
	}
	if did := linesOf(log); !slices.Equal(did, []string{"pause", "unpause"}) {
		t.Errorf("Docker did %v", did)
	}
	if k.unsure() {
		t.Error("it asks again")
	}

	// One of the box's is undone to that.
	w.is(func() { w.sees = [][]string{{"touched", m.at}} })
	changesLater(t, k, m, "changed\n")
	if why, _ := k.once(t.Context()); !strings.Contains(why, agentsDoing+" changed CLAUDE.md") {
		t.Errorf("what the watch tells when it is asked ends it for %q", why)
	}
	if did := linesOf(log); !slices.Equal(did, []string{"pause", "unpause", "pause"}) {
		t.Errorf("a box that ends goes on: Docker did %v", did)
	}
	k.over, k.why = true, nil
	k.look(t.Context())
	if got, _ := os.ReadFile(m.at); string(got) != "newer rules\n" {
		t.Errorf("it was put back to %q", got)
	}
}

// A file that was replaced has no mount for a moment, and where the watch hears of what the user
// does as well, or of what is no sign of anybody's, nobody can always tell whose doing the rest
// was. What can have git run a program is undone then, and anything else is the user's.
func TestBoxUndoesWhatRunsPrograms(t *testing.T) {
	const (
		plain = "[core]\n\tbare = false\n"
		runs  = plain + "\tfsmonitor = x\n"
		new_  = ".git/config has a new setting that can have git run a program (core.fsmonitor), and FreeLoop cannot tell whether that was you or the agent"
	)
	for name, c := range map[string]struct {
		file, before, after string
		// others and all are what the watch hears, sees is what it tells of the file, and
		// inPlace that it was not replaced, so that its mount held.
		others, all bool
		sees        string
		inPlace     bool
		why         string
		said        string
	}{
		"once":                     {after: runs, others: true, all: true},
		"twice":                    {after: runs, others: true, all: true, sees: "twice", why: new_},
		"twice, and harmless":      {after: plain + "[user]\n\tname = a\n", others: true, all: true, sees: "twice"},
		"closed":                   {after: runs, sees: "closed", why: new_},
		"closed, and harmless":     {after: plain + "[user]\n\tname = a\n", sees: "closed"},
		"closed, with its mount":   {after: runs, sees: "closed", inPlace: true},
		"closed, not git's":        {file: "CLAUDE.md", before: "a\n", after: "b\n", sees: "closed", said: "CLAUDE.md was replaced while the agent was at work"},
		"some is heard":            {after: runs, others: true, why: new_},
		"some, with its mount":     {after: runs, others: true, inPlace: true},
		"some, and harmless":       {after: plain + "[remote \"o\"]\n\turl = https://example.com/a\n", others: true},
		"the box alone is heard":   {after: runs},
		"it was there":             {before: runs, after: runs + "[user]\n\tname = a\n", others: true},
		"it was another":           {before: plain + "\tfsmonitor = mine\n", after: runs, others: true, why: new_},
		"another folder's":         {file: ".git/commondir", before: "../a\n", after: "../other\n", others: true, why: ".git/commondir leads git to other settings, and"},
		"nothing that is git's":    {file: "CLAUDE.md", before: "a\n", after: "b\n", others: true},
		"where a worktree's leads": {file: "tree/.git", before: "gitdir: /a\n", after: "gitdir: /other\n", others: true, why: "tree/.git leads git to other settings, and"},
	} {
		for _, over := range []bool{false, true} {
			file, before := cmp.Or(c.file, ".git/config"), cmp.Or(c.before, plain)
			root := filepath.Join(Canonical(t.TempDir()), "project")
			put(t, root, map[string]string{file: before, ".git/x": ""})
			k, m, w := fileKeeper(t, root, file)
			k.others, k.all = c.others, c.all
			k.gits = []*gitFolder{{dir: filepath.Join(root, ".git"), old: true}}
			var said []string
			k.b.say = func(s string) { said = append(said, s) }
			dockerDoes(t, k, "echo '{}'")
			if c.sees != "" {
				w.is(func() { w.sees = [][]string{{c.sees, m.at}} })
			}
			if c.inPlace {
				changesLater(t, k, m, c.after)
			} else {
				if why, _ := k.once(t.Context()); why != "" {
					t.Fatalf("%s, before: %q", name, why)
				}
				put(t, root, map[string]string{"new": c.after})
				if err := os.Rename(filepath.Join(root, "new"), m.at); err != nil {
					t.Fatal(err)
				}
			}
			if over {
				k.lastLook(t.Context())
			} else if why, _ := k.once(t.Context()); (why == "") != (c.why == "") || !strings.Contains(why, c.why) {
				t.Errorf("%s: it ends for %q", name, why)
			} else if why != "" {
				k.why = nil
				k.lastLook(t.Context())
			}
			want, told := c.after, ""
			if c.why != "" {
				want, told = before, c.why
			}
			if got, _ := os.ReadFile(m.at); string(got) != want {
				t.Errorf("%s, over %v: it is %q", name, over, got)
			}
			if len(k.why) != len(strings.Fields(told[:min(len(told), 1)])) || told != "" && (!strings.Contains(k.why[0].text, told) || !strings.Contains(k.why[0].text, ". Its earlier content is back, and what it had become is ")) {
				t.Errorf("%s, over %v: the user is told %v", name, over, k.why)
			}
			if all := strings.Join(said, ""); (all == "") != (c.said == "") || !strings.Contains(all, c.said) {
				t.Errorf("%s, over %v: it says %q", name, over, said)
			}
		}
	}
}

// A new file with the number of the one it replaced looks as if it had been changed in place, and
// only the check of the mounts finds that it has none.
func TestBoxFindsWhatWasReplacedUnseen(t *testing.T) {
	const plain, runs = "[core]\n", "[core]\n\tfsmonitor = x\n"
	for name, c := range map[string]struct {
		all, made bool
		want      string
	}{"some is heard": {made: true, want: plain}, "all is heard": {all: true, made: true, want: runs}, "its mount held": {want: runs}} {
		root := filepath.Join(Canonical(t.TempDir()), "project")
		put(t, root, map[string]string{".git/config": plain})
		k, m, _ := fileKeeper(t, root, ".git/config")
		k.others, k.all, k.gits = true, c.all, []*gitFolder{{dir: filepath.Join(root, ".git"), old: true}}
		dockerDoes(t, k, "echo '{}'")
		changesLater(t, k, m, runs)
		if c.made {
			k.mounted(t.Context(), mounted{Made: []string{k.d.Inside(m.at)}})
		}
		k.once(t.Context())
		k.lastLook(t.Context())
		if got, _ := os.ReadFile(m.at); string(got) != c.want {
			t.Errorf("%s: it is %q", name, got)
		}
	}
}

// What took the place of a file, or of the project's folder, before the keeper first looked is
// noticed too: on Windows Go would ask only then which one was mounted.
func TestBoxKnowsWhatItMounted(t *testing.T) {
	root := filepath.Join(Canonical(t.TempDir()), "project")
	at := filepath.Join(root, "CLAUDE.md")
	rules := map[string]string{"CLAUDE.md": "rules\n"}
	replace := func(p string) {
		t.Helper()
		if err := os.Rename(p, p+"-was"); err != nil {
			t.Fatal(err)
		}
		put(t, root, rules)
	}
	put(t, root, rules)
	mounts, err := Confinement{Write: []string{root}, Protected: []string{at}}.boxMounts("", "")
	if err != nil {
		t.Fatal(err)
	}
	replace(at)
	g := gitKeeper(t, root)
	g.b.given, g.b.unguarded = make(chan []byte, 8), make(chan struct{})
	k := newKeeper(g.d, g.b, g.o, "", mounts, swept{})
	if len(k.kept) != 1 || k.kept[0].is != nil {
		t.Fatalf("a file that was replaced before the box started is taken for the one it has: %+v", k.kept)
	}
	k.refresh(k.kept[0])
	replace(at)
	if !k.refresh(k.kept[0]) {
		t.Error("a file that was replaced after the first look is taken for the one there was")
	}
	replace(root)
	if why, _ := k.once(t.Context()); why != "the folder "+root+" was moved, deleted or replaced" {
		t.Errorf("another folder is in the project's place, and the box ends for %q", why)
	}
}

// Instructions that came with another folder may be anybody's, so they stay and the user is told
// of them. Of what the watch says nothing of it was the user.
func TestBoxTellsOfWhatCameWithAFolder(t *testing.T) {
	for name, came := range map[string]bool{"the watch saw it come": true, "it saw nothing": false} {
		root := filepath.Join(Canonical(t.TempDir()), "project")
		put(t, root, map[string]string{"lib/CLAUDE.md": "rules\n", "new/CLAUDE.md": "others\n"})
		k, m, w := fileKeeper(t, root, "lib/CLAUDE.md")
		dockerDoes(t, k, "echo '{}'")
		var said []string
		k.b.say = func(s string) { said = append(said, s) }
		if why, _ := k.once(t.Context()); why != "" {
			t.Fatal(why)
		}
		for _, move := range [][2]string{{"lib", "was"}, {"new", "lib"}} {
			if err := os.Rename(filepath.Join(root, move[0]), filepath.Join(root, move[1])); err != nil {
				t.Fatal(err)
			}
		}
		if came {
			w.is(func() { w.sees = [][]string{{"came", m.at}} })
		}
		for range 3 {
			if why, _ := k.once(t.Context()); why != "" {
				t.Errorf("%s: the box ends for %q", name, why)
			}
			m.since = m.since.Add(-time.Hour)
		}
		if told := strings.Contains(strings.Join(said, "\n"), "lib/CLAUDE.md was replaced while the agent was at work"); told != came {
			t.Errorf("%s: the user was told %q", name, said)
		}
		if got, _ := os.ReadFile(m.at); string(got) != "others\n" || string(m.good) != "others\n" {
			t.Errorf("%s: it is %q and is to have %q", name, got, m.good)
		}
	}
}

// What cannot be stopped may write on, so nothing of its files is touched, and the user is told.
func TestBoxLeavesWhatRunsOn(t *testing.T) {
	const gone = "echo 'Cannot connect to the Docker daemon'; exit 1"
	for name, c := range map[string]struct {
		rm, inspect string
		back        bool
	}{
		"it runs on":          {rm: "echo did not receive an exit event; exit 1", inspect: "echo running"},
		"it had ended":        {rm: "echo did not receive an exit event; exit 1", inspect: "echo exited", back: true},
		"it is not there":     {rm: "echo did not receive an exit event; exit 1", inspect: "echo no such object: c; exit 1", back: true},
		"Docker is not there": {rm: gone, inspect: gone, back: runtime.GOOS != "linux"},
	} {
		root := filepath.Join(Canonical(t.TempDir()), "project")
		put(t, root, map[string]string{"CLAUDE.md": "rules\n"})
		k, m, _ := fileKeeper(t, root, "CLAUDE.md")
		dockerDoes(t, k, `case "$1" in rm) `+c.rm+` ;; inspect) `+c.inspect+` ;; esac`)
		if why, _ := k.once(t.Context()); why != "" {
			t.Fatal(why)
		}
		if err := os.WriteFile(m.at, []byte("changed\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		k.hear([]string{"touched", m.at})
		why, _ := k.once(t.Context())
		told := k.last(why)
		got, _ := os.ReadFile(m.at)
		if c.back {
			if string(got) != "rules\n" || k.b.left != nil || !strings.Contains(told, "Its earlier content is back") {
				t.Errorf("%s: it is %q, and the user is told %q", name, got, told)
			}
			continue
		}
		if string(got) != "changed\n" || k.b.left == nil || !strings.Contains(told, agentsDoing+" changed CLAUDE.md") || !strings.Contains(told, "Docker did not say that it has ended (") || !strings.HasSuffix(told, "before you use them, first at CLAUDE.md") {
			t.Errorf("%s: it is %q, and the user is told %q", name, got, told)
		}
	}
}

// A folder that is mounted on itself to stay in its place changes with every file git makes in
// it, and starts no look at the mounts.
func TestBoxLooksAtNoFolderInPlace(t *testing.T) {
	root := filepath.Join(Canonical(t.TempDir()), "project")
	put(t, root, map[string]string{".git/config": "[core]\n"})
	k, m, _ := fileKeeper(t, root, ".git/config")
	at := filepath.Join(root, ".git")
	fi, _ := os.Lstat(at)
	folder := &keptMount{boxMount: boxMount{at: at, write: true, is: fi}}
	k.kept = append(k.kept, folder)
	k.files()
	k.check = time.Time{}
	put(t, root, map[string]string{".git/index.lock": ""})
	if k.files(); !k.check.IsZero() {
		t.Error("a file in the folder has it look at the mounts")
	}
	put(t, root, map[string]string{".git/config": "[core]\n\tbare = false\n"})
	if k.files(); k.check.IsZero() == (runtime.GOOS == "linux") {
		t.Errorf("for the file itself, which is %q now, it looks at %v", m.fresh, k.check)
	}
}

// Without the watch's answer, and without a halt, nobody knows who changed a file.
func TestBoxEndsWhenNobodyKnows(t *testing.T) {
	defer func(d time.Duration) { keepAnswer = d }(keepAnswer)
	keepAnswer = 300 * time.Millisecond
	root := filepath.Join(Canonical(t.TempDir()), "project")
	put(t, root, map[string]string{"CLAUDE.md": "rules\n"})

	k, m, w := fileKeeper(t, root, "CLAUDE.md")
	dockerDoes(t, k, "exit 0")
	changesLater(t, k, m, "changed\n")
	w.is(func() { w.mute = true })
	if why, _ := k.once(t.Context()); why != noAnswer || string(m.good) != "rules\n" {
		t.Errorf("without an answer it ends for %q, and the file is to have %q", why, m.good)
	}

	put(t, root, map[string]string{"CLAUDE.md": "rules\n"})
	k, m, _ = fileKeeper(t, root, "CLAUDE.md")
	k.others = false
	dockerDoes(t, k, "echo cannot; exit 1")
	changesLater(t, k, m, "changed\n")
	if why, _ := k.once(t.Context()); !strings.Contains(why, "could not halt it") || string(m.good) != "rules\n" {
		t.Errorf("when it cannot be halted it ends for %q, and the file is to have %q", why, m.good)
	}

	// It asks when nothing has happened, too.
	k, _, w = fileKeeper(t, root, "CLAUDE.md")
	if k.askedAt = time.Now().Add(-time.Hour); k.asked != 0 {
		t.Fatal("it asked already")
	}
	if why, _ := k.once(t.Context()); why != "" || k.asked != 1 {
		t.Errorf("it ends for %q, and asked %d times", why, k.asked)
	}
	for until := time.Now().Add(10 * time.Second); k.heard < 1 && time.Now().Before(until); time.Sleep(time.Millisecond) {
		k.once(t.Context())
	}
	w.is(func() { w.mute = true })
	k.askedAt = time.Now().Add(-time.Hour)
	k.once(t.Context())
	time.Sleep(2 * keepAnswer)
	if why, _ := k.once(t.Context()); why != noAnswer || k.heard != 1 {
		t.Errorf("after %d answers it ends for %q", k.heard, why)
	}
}

// A repository that only a sweep found is the user's when the watch, asked, says nothing.
func TestBoxAsksWhoseARepositoryIs(t *testing.T) {
	slowGit(t)
	for name, c := range map[string]struct {
		tells, more bool
		why         string
	}{
		"the user's": {},
		"the box's":  {tells: true, why: agentsDoing + " made sub/.git"},
		// It did not get to look into the folder.
		"nobody knows": {more: true, why: agentsDoing + " made sub/.git"},
	} {
		t.Run(name, func(t *testing.T) {
			root := filepath.Join(Canonical(t.TempDir()), "project")
			put(t, root, map[string]string{"CLAUDE.md": "rules\n"})
			k, _, w := fileKeeper(t, root, "CLAUDE.md")
			k.others = false
			dockerDoes(t, k, "exit 0")
			if why, _ := k.once(t.Context()); why != "" {
				t.Fatal(why)
			}
			at := filepath.Join(root, "sub", ".git")
			put(t, root, map[string]string{
				"sub/.git/HEAD": "ref: refs/heads/main\n", "sub/.git/objects/": "", "sub/.git/refs/": "", "sub/.git/config": "[core]\n\tfsmonitor = x\n",
			})
			w.is(func() {
				w.more = c.more
				if c.tells {
					w.sees = [][]string{{"there", at}}
				}
			})
			k.foundAll(k.d.opts.Box.sweep(t.Context()))
			why := ""
			for pause, times := time.Duration(0), 0; why == "" && pause == 0 && times < 100; times++ {
				why, pause = k.once(t.Context())
			}
			if (why == "") != (c.why == "") || !strings.Contains(why, c.why) {
				t.Errorf("it ends for %q, want %q", why, c.why)
			}
			if len(k.gits) != 1 || k.gits[0].theirs != (c.why == "") {
				t.Errorf("the repositories: %+v", k.gits)
			}
		})
	}
}

// Looking takes a small part of the time, but the box that makes it take long gains no more
// than a moment by that.
func TestBoxLooksAgain(t *testing.T) {
	for _, c := range [][3]time.Duration{
		// how long looking took, and how long until it looks again, and sweeps again
		{0, keepEvery, sweepEvery},
		{4 * time.Millisecond, keepEvery, sweepEvery},
		{50 * time.Millisecond, time.Second, sweepEvery},
		{time.Second, keepLeast, 50 * time.Second},
		{time.Hour, keepLeast, sweepLeast},
	} {
		if got := ease(keepEvery, 20*c[0], keepLeast); got != c[1] {
			t.Errorf("after a look of %v it looks again in %v, want %v", c[0], got, c[1])
		}
		if got := ease(sweepEvery, 50*c[0], sweepLeast); got != c[2] {
			t.Errorf("after a sweep of %v it sweeps again in %v, want %v", c[0], got, c[2])
		}
	}
}
