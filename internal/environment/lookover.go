package environment

import (
	"context"
	"maps"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"
)

// The system's own sandbox (ENV-009) goes by the names of files, and a name does not tell all.
// On a Mac a folder can be put together among the sandbox's temporary files, where a program
// may write anything, and moved into the project with what is in it: a repository whose
// settings have git run a program, or instructions for another agent. Linux's keeps what is
// there when a command starts, and nothing that comes after.
//
// So a folder of the project with a repository in it keeps its place, or it could be swapped
// for another. And what the commands left is looked through when they are done, and from time
// to time while one runs, with the eyes of a box's keeper (boxkeep.go): a new repository that
// would have git run a program is taken out, and the user is told of it, and of other new files
// that programs go by.
//
// Whose doing something was, the files tell themselves: the system notes when one was changed
// or moved, and no program can set that. What a program does that hides from FreeLoop and lives
// on after its command is seen by the next look, if there is one.
//
// What was there when a command started, Linux's sandbox keeps by mounts, and one goes with its
// file when something outside replaces that, as git config does with .git/config. A command that
// still runs can write the new file then. A box's keeper mounts it again (box/mount.py). Here
// nothing prevents that, and nobody can tell afterwards whose doing a change was: a command is
// the same user as they are themselves. So what became of git's settings is told, and not undone,
// as it may be the user's own (uncovered).

const (
	// lookSlack is how far the system's idea of when a file changed may be off.
	lookSlack = 100 * time.Millisecond
	// inSandbox is whose doing it is.
	inSandbox = "a command in the sandbox"
)

type lookover struct {
	l *Local
	k *keeper
	// byMount says that the sandbox keeps what is read-only by mounts, as Linux's does, and not
	// by its name.
	byMount bool

	// looking is held while it looks. there is what had a name that matters when it last did,
	// from when looked is.
	looking sync.Mutex
	there   map[string]sighting
	looked  time.Time

	mu sync.Mutex
	// runs counts the commands that run, and since is when the first began that no look came
	// after, zero for none. next is the look to come, at due.
	runs  int
	since time.Time
	next  *time.Timer
	due   time.Time
	// done is when the last look was through, and took how long it took.
	done time.Time
	took time.Duration
}

// sighting is a file as it was seen, and whether a command made it.
type sighting struct {
	is   os.FileInfo
	as   stamp
	made bool
}

func newLookover(l *Local, o *SandboxOptions) *lookover {
	opts := &BoxOptions{Names: o.Names, Aside: o.Aside}
	return &lookover{l: l, byMount: runtime.GOOS == "linux", there: map[string]sighting{}, k: &keeper{
		d: &Docker{host: l, opts: DockerOptions{Root: l.root, Box: opts}}, b: &box{what: "sandbox", say: o.Say}, o: opts,
		told: map[string]bool{}, over: true, wake: make(chan struct{}, 1),
	}}
}

// isGit reports a name that makes the folder it is in, or the file, a repository to git.
func isGit(p string) bool {
	name := FoldPath(filepath.Base(p))
	return name == ".git" || name == "head"
}

// learns takes the folders that c writes as they are, those it does not know yet, and returns
// the folders that are to keep their place while a command runs.
func (w *lookover) learns(c Confinement) (inPlace []string) {
	w.looking.Lock()
	defer w.looking.Unlock()
	k, now := w.k, time.Now()
	more := &BoxOptions{Names: k.o.Names, Confinement: Confinement{Repositories: c.Repositories}}
	for _, dir := range c.Write {
		if fi, err := identified(os.Stat(dir)); err == nil && !slices.ContainsFunc(k.roots, func(r boxMount) bool { return r.at == dir }) {
			k.roots = append(k.roots, boxMount{at: dir, write: true, is: fi})
			more.Confinement.Write = append(more.Confinement.Write, dir)
		}
	}
	w.mu.Lock()
	quiet := w.since.IsZero()
	w.mu.Unlock()
	if quiet {
		// Nothing ran in the sandbox since the last look, so what there is now is the user's.
		k.kept = nil
	}
	if quiet || len(more.Confinement.Write) > 0 {
		for _, p := range c.Protected {
			if fi, err := identified(os.Lstat(p)); err == nil && !k.isMount(p) {
				m := &keptMount{boxMount: boxMount{at: p, file: !fi.IsDir(), is: fi}}
				k.refresh(m) // what it is to have is what it has now
				k.kept = append(k.kept, m)
			}
		}
	}
	if len(more.Confinement.Write) > 0 {
		k.o.Confinement.Write = append(k.o.Confinement.Write, more.Confinement.Write...)
		k.o.Confinement.Repositories = c.Repositories
		for _, dir := range c.Repositories {
			k.repository(dir, "", false)
		}
		for _, g := range k.gits {
			if g.seen == nil {
				g.old, g.seen = true, g.state()
				k.unfinished(context.Background(), g, 0, nil)
			}
		}
		there, _ := w.sees(more)
		maps.Copy(w.there, there)
		if w.looked.IsZero() {
			w.looked = now
		}
	}
	for p := range w.there {
		// Instructions in a subfolder let go of it, as in a box, and so does a file that is
		// only named HEAD.
		if slices.ContainsFunc(c.ProtectedNames, func(n string) bool { return FoldPath(n) == FoldPath(filepath.Base(p)) }) ||
			FoldPath(filepath.Base(p)) == "head" && !LooksBare(filepath.Dir(p)) {
			continue
		}
		for _, dir := range outer(p) {
			if !slices.ContainsFunc(k.roots, func(r boxMount) bool { return dir != r.at && within(dir, r.at) }) {
				break
			}
			if !slices.Contains(inPlace, dir) {
				inPlace = append(inPlace, dir)
			}
		}
	}
	slices.Sort(inPlace) // a folder before those in it
	return inPlace
}

// sees looks through the folders of o, and says whether it got to all of them.
func (w *lookover) sees(o *BoxOptions) (there map[string]sighting, all bool) {
	ctx, cancel := context.WithTimeout(context.Background(), sweepMost)
	defer cancel()
	found := o.sweep(ctx)
	there = map[string]sighting{}
	for _, p := range found.names {
		if fi, err := identified(os.Lstat(p)); err == nil {
			there[p] = sighting{is: fi, as: asIs(p)}
		}
	}
	return there, !found.cut
}

// begins has it look from time to time while a command runs, and once more after ended.
func (w *lookover) begins() (ended func()) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.runs++; w.since.IsZero() {
		w.since = time.Now()
	}
	w.in(ease(sweepEvery, 50*w.took, sweepLeast))
	return sync.OnceFunc(func() {
		w.mu.Lock()
		defer w.mu.Unlock()
		w.runs--
		w.in(time.Until(w.done.Add(ease(0, 20*w.took, sweepEvery))))
	})
}

// in has it look after wait, unless it does before that. mu is held.
func (w *lookover) in(wait time.Duration) {
	due := time.Now().Add(wait)
	if w.next != nil {
		if !due.Before(w.due) {
			return
		}
		w.next.Stop()
	}
	w.due, w.next = due, time.AfterFunc(wait, w.look)
}

// look looks through what the commands since the last look left.
func (w *lookover) look() {
	w.looking.Lock()
	defer w.looking.Unlock()
	began := time.Now()
	w.mu.Lock()
	since := w.since
	w.since = time.Time{}
	if w.next != nil {
		w.next.Stop()
		w.next = nil
	}
	runs := w.runs > 0 || w.l.Lingers()
	if runs {
		w.since = began
	}
	w.mu.Unlock()
	if since.IsZero() {
		return
	}
	defer func() {
		w.mu.Lock()
		defer w.mu.Unlock()
		if w.done, w.took = time.Now(), time.Since(began); runs {
			w.in(ease(sweepEvery, 50*w.took, sweepLeast))
		}
	}()
	k := w.k
	defer k.failed(func() { k.say(keeperFailed + ": look at them before you use the project") })

	there, all := w.sees(k.o)
	for _, p := range slices.Sorted(maps.Keys(there)) {
		s := there[p]
		same := func(was sighting) bool { return os.SameFile(was.is, s.is) && (isGit(p) || was.as == s.as) }
		if was, known := w.there[p]; known && same(was) {
			s.made = was.made
			there[p] = s
			continue
		}
		moved := false
		for _, was := range w.there {
			moved = moved || !was.made && same(was)
		}
		// Between the last look and the first command after it, nothing ran in the sandbox.
		when := w.changed(p)
		theirs := !when.Before(w.looked) && when.Before(since.Add(-lookSlack))
		if moved || theirs && !isGit(p) {
			continue
		}
		s.made = !theirs
		there[p] = s
		if !k.isGits(p, theirs) {
			k.isNew(p)
		}
	}
	if !all {
		k.say("FreeLoop could not look through all that the commands in the sandbox left, as the project has so many files. Look at what is new before you use it, a Git repository above all.")
		maps.Copy(w.there, there)
		there = w.there
	}
	w.there, w.looked = there, began

	settled := time.Duration(0)
	if runs {
		settled = keepSure
	}
	ctx, cancel := context.WithTimeout(context.Background(), sweepMost)
	defer cancel()
	for i := 0; i < len(k.gits); i++ {
		g := k.gits[i]
		k.unfinished(ctx, g, settled, k.say)
		state := g.state()
		if slices.Equal(state, g.seen) {
			continue
		}
		g.seen = state
		switch at, why := k.runs(ctx, g); {
		case why == "":
		case g.theirs:
			k.finds(at, "while the agent was at work, "+k.short(at)+" became "+why+". If that was not you, undo it before you use Git there")
		default:
			k.takeOut(at, inSandbox+" made %s, "+why)
		}
	}
	if w.byMount {
		w.uncovered(ctx)
	}
	for _, f := range k.why {
		k.say(strings.ToUpper(f.text[:1]) + f.text[1:] + ".")
	}
	k.why = nil
	k.tellsNew()
}

// uncovered tells of what was read-only for the commands and is not as it was before them, where
// that can have git run a program: it may have lost its mount to a change of the user's, and a
// command have written the rest. It says so, keeps the file as it was beside, and takes what is
// there as the user's from now on.
func (w *lookover) uncovered(ctx context.Context) {
	k := w.k
	for _, m := range k.kept {
		lost := k.refresh(m)
		if !k.writable(m.at) {
			continue // the user's alone
		}
		why := ""
		switch {
		case m.changed():
			m.doubt = true
			if why = k.doubtful(ctx, m); ctx.Err() != nil {
				why = k.short(m.at) + " changed, and FreeLoop could not look at it in time"
			}
			if why == "" && !k.gitsOwn(m.at) {
				k.isNew(m.at) // settings that git's own include, or instructions
			}
		case lost && FoldPath(filepath.Base(m.at)) == "hooks" && k.gitsOwn(m.at):
			if hook := aHook(m.at); hook != "" {
				why = k.short(m.at) + " was replaced and has " + hook + ", and FreeLoop cannot tell whether that was you or the agent"
			}
		}
		if why != "" {
			why += ". If it was not you, undo it before you use Git there"
			if m.good != nil {
				if at, err := k.keepAside(m.at, m.good); err == nil {
					why += ": the file as it was is " + at
				}
			}
			k.finds(m.at, why)
		}
		m.good, m.doubt = m.fresh, false
	}
}

// changed is when p came to be there as it is: for a file when it was changed itself, and for a
// repository also when a folder it is in was made, moved or written in.
func (w *lookover) changed(p string) time.Time {
	at := asIs(p).changed
	if isGit(p) {
		for _, dir := range outer(p) {
			if !slices.ContainsFunc(w.k.roots, func(r boxMount) bool { return dir != r.at && within(dir, r.at) }) {
				break
			}
			at = max(at, asIs(dir).changed)
		}
	}
	return time.Unix(0, at)
}
