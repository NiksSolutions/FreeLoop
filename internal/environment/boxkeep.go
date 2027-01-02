package environment

import (
	"bytes"
	"cmp"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

// What a box has read-only is mounted so, and a mount holds for a file under its name. Three
// things get around that, and a box has a keeper for them, which looks at the files
// themselves for as long as it runs (ENV-012):
//
//   - Something outside the box replaces the file, as git config and many editors do. The
//     mount goes with the old file, so it is made again, with the box halted meanwhile.
//   - The disk ignores case, so .git/CONFIG is .git/config under a name without a mount.
//     The guard's watch tells of it, and the box ends.
//   - There was nothing to mount. For a git folder that would have git run a program on this
//     computer the box ends too. Of other new files that programs go by, such as an AGENTS.md
//     in a subfolder, the user is told.
//
// What the watch says of a protected file comes before all else, and nothing else takes the
// keeper long at a time: a box can give it any amount to do, to change such a file meanwhile.
//
// That the watch says nothing of a change means that the user made it, and counts only once
// the box was halted and the watch has answered since: a program in the box could be on its
// way through the kernel, which tells of what it did as it comes out. A watch that does not
// answer ends the box.
//
// A file that was replaced can be written by the box too until it has its mount again, and
// where the watch also hears of what is done outside, it cannot always tell whose doing a
// change was. One that can have git run a program on this computer is undone then.
//
// What the box did past its mounts is undone when nothing runs in it any more: before, a
// folder could become a link to somewhere else under the keeper's hands. It looks through
// everything once more then, however the box ended, for what was done at the last moment.

const (
	// keepEvery is how often the files are looked at, and keepLeast how often at least.
	keepEvery = 500 * time.Millisecond
	keepLeast = 2 * time.Second
	// keepSure is how long a file has to have been as it is before the box is halted to see
	// whose change that was: an editor may write it in more than one go.
	keepSure = 2 * time.Second
	// keepMost is the size up to which a read-only file can be put back.
	keepMost = 1 << 20
	// keepLast is how long the watch is given to tell the last it saw.
	keepLast = 10 * time.Second
	// keepNames is how many new files the user is told of by name at a time.
	keepNames = 20
	// keepAtATime is how long the keeper sees to one kind of thing before it comes back to the
	// protected files.
	keepAtATime = 100 * time.Millisecond
	// keepBehind and keepBehindGits are how much may wait to be seen to, and how many
	// repositories. No project makes that at once.
	keepBehind, keepBehindGits = 100_000, 500
)

// Variables for the tests, which wait less.
var (
	// keepAsking is how often the watch is asked whether it is there, and keepAnswer how long
	// it may take to answer.
	keepAsking = 10 * time.Second
	keepAnswer = 30 * time.Second
)

// keptMount is a mount of a box on something in a folder the box writes.
type keptMount struct {
	boxMount
	// good is the content the file is to have, as it was at the start and as the user has
	// made it since, and fresh what it has had since then; nil where it is no file, or a big
	// one. read says that both have been looked at.
	good, fresh []byte
	mode        os.FileMode
	now         stamp
	since       time.Time
	read        bool
	// touched is when the box last changed it, or so the watch said while its content was
	// the same, and undo that it is to have its earlier content again: for the box's doing, or
	// for why, when nobody can tell whose doing it was.
	touched time.Time
	undo    bool
	why     string
	// gone says there was nothing at its path, and bare that something else took its place, both
	// until its mount is made again; doubt that the box may have had a hand in that; and opened
	// that it had the file open by another spelling, and may still.
	gone, bare, doubt, opened, told bool
}

// changed reports another content than the file is to have.
func (m *keptMount) changed() bool {
	return m.is != nil && ((m.good == nil) != (m.fresh == nil) || !bytes.Equal(m.good, m.fresh))
}

// finding is what the box did past what it may do: to the file or folder at, in words.
type finding struct{ at, text string }

type keeper struct {
	d *Docker
	b *box
	// o says what is kept of the container, d's box or a user's own (DockerOptions.Keep).
	o     *BoxOptions
	image string // the guard's
	roots []boxMount
	kept  []*keptMount
	gits  []*gitFolder
	// half is what is half done in them, by its folder.
	half map[string]*begun

	// names are the files and folders that other programs go by, as they were when last
	// looked at, but for what the box has read-only.
	names map[string]stamp
	// check is when to see whether every mount is still there, zero for not, and checked where
	// that brings what it did, which checking says is on its way.
	check    time.Time
	checked  chan mounted
	checking bool
	// todo is what the watch said, but for that of the protected files, and what a sweep found,
	// until it is seen to. round counts the times all repositories were looked at, and midway
	// says that not all were in this one.
	todo   [][]string
	round  int
	midway bool
	// made are new files the user has yet to be told of, the last from quiet, and told those
	// they know of. links are the submodules that have been looked at, and shut the folders
	// that are closed to the app, since when; wasShut were so before the box started.
	made                 []string
	quiet                time.Time
	told, links, wasShut map[string]bool
	shut                 map[string]time.Time

	// swept is when the last sweep was through, zero while one is on its way, every how often
	// there is one, and found where it brings what it found.
	swept time.Time
	every time.Duration
	found chan swept
	// others says that the watch also hears of what is done outside the box, and all that it
	// hears of all of it; and others alone that nobody knows whose doing something was.
	others, all bool
	// asked counts what the watch was asked, the last time at askedAt, and heard is the last
	// it has answered, on answers. doubts are the names that a sweep found and the watch has
	// not told of, until it is asked for them.
	asked, heard int
	askedAt      time.Time
	answers      chan []string
	doubts       []string
	// took is how long looking took last.
	took struct{ look, sweep time.Duration }

	// aliases says that the disk ignores case, so that a file has other names than its own.
	aliases bool

	// looking is held while it looks. over says that nothing runs in the box any more, why is
	// what the box ends for, or ended, and out what it changed in folders that are read-only.
	looking sync.Mutex
	over    bool
	why     []finding
	out     []string

	mu sync.Mutex
	// urgent is what the watch said of the protected files, and said the rest.
	urgent, said [][]string
	wake         chan struct{}
}

// newKeeper is the keeper of a box that nothing runs in yet. before are the names there are.
func newKeeper(d *Docker, b *box, o *BoxOptions, image string, mounts []boxMount, before swept) *keeper {
	k := &keeper{
		d: d, b: b, o: o, image: image, names: map[string]stamp{}, told: map[string]bool{}, links: map[string]bool{},
		wasShut: map[string]bool{}, shut: map[string]time.Time{},
		swept: time.Now(), found: make(chan swept, 1), checked: make(chan mounted, 1), wake: make(chan struct{}, 1),
		answers: make(chan []string, 8), askedAt: time.Now(),
		// A file that was replaced here just before the box started may have been mounted as
		// it was, which file sharing notices later.
		check: time.Now().Add(keepSure),
	}
	k.took.sweep = before.took
	c := o.Confinement
	for _, m := range mounts {
		if m.unwatched {
			continue
		}
		root := slices.Contains(c.Write, m.at)
		if root {
			k.roots = append(k.roots, m)
		}
		// One that is written, in a folder that is not, goes with that folder's mount and is made
		// again after it.
		if slices.ContainsFunc(mounts, func(o boxMount) bool { return o.at != m.at && within(m.at, o.at) && !(root && o.write) }) {
			k.kept = append(k.kept, &keptMount{boxMount: m})
		}
	}
	ctx := context.Background()
	for _, dir := range c.Repositories {
		k.repository(dir, "", false)
	}
	for _, dir := range o.looks() {
		if out, ok := k.gitCommand(ctx, dir, nil, "rev-parse", "--absolute-git-dir"); ok {
			own := Canonical(strings.TrimSpace(out))
			if i := slices.IndexFunc(k.gits, func(g *gitFolder) bool { return g.dir == own }); i >= 0 {
				k.gits[i].work = dir
			}
		}
	}
	for _, m := range k.kept {
		if m.file && FoldPath(filepath.Base(m.at)) == "head" {
			k.repository(filepath.Dir(m.at), "", false)
		}
	}
	for _, g := range k.gits {
		g.old = true
	}
	for _, p := range before.shut {
		k.wasShut[p] = true
	}
	// What is there and not read-only is as the user has it, and what the box makes of it is not.
	for _, p := range before.names {
		if !k.readOnly(p) && !k.isMount(p) {
			k.names[p] = asIs(p)
			k.isGits(p, true)
		}
	}
	if i := slices.IndexFunc(k.kept, func(m *keptMount) bool { return m.file }); i >= 0 {
		dir, name := filepath.Split(k.kept[i].at)
		k.aliases = k.kept[i].is != nil && slices.ContainsFunc([]string{strings.ToUpper(name), strings.ToLower(name)}, func(n string) bool {
			fi, err := os.Lstat(dir + n)
			return n != name && err == nil && os.SameFile(fi, k.kept[i].is)
		})
	}
	for _, g := range k.gits {
		g.seen, g.index = g.state(), g.indexState()
		k.unfinished(ctx, g, 0, nil)
		for _, p := range k.submodules(ctx, g) {
			k.links[p] = true
		}
	}
	// What the files are to have is what they have now.
	for _, m := range k.kept {
		if k.refresh(m) {
			m.is = nil // it was replaced since: its mount is made again
		}
	}
	return k
}

func (k *keeper) isMount(p string) bool {
	return slices.ContainsFunc(k.kept, func(m *keptMount) bool { return m.at == p })
}

// hear takes what the watch said.
func (k *keeper) hear(said []string) {
	k.mu.Lock()
	switch said[0] {
	case "touched", "twice", "closed", "opened", "lost", "came":
		k.urgent = append(k.urgent, said)
	case "now":
		select {
		case k.answers <- said:
		default: // nobody asked that often
		}
	default:
		k.said = append(k.said, said)
	}
	k.mu.Unlock()
	k.awake()
}

// asks has the watch tell all it has seen by now, with names also of what is in new folders,
// and answer then.
func (k *keeper) asks(names ...string) {
	k.asked, k.askedAt = k.asked+1, time.Now()
	k.b.tell(append([]string{"now", strconv.Itoa(k.asked)}, names...))
}

// answered waits for the answer to the last asks, for no longer than wait. What the watch saw
// until then has been heard, and all says that it got to all of it.
func (k *keeper) answered(ctx context.Context, wait time.Duration) (all, ok bool) {
	all = true
	take := func(said []string) {
		k.heard, _ = strconv.Atoi(append(said, "")[1])
		all = len(said) < 3
	}
	limit := time.After(wait)
	for k.heard < k.asked {
		select {
		case said := <-k.answers:
			take(said)
			continue
		default:
		}
		select {
		case said := <-k.answers:
			take(said)
		case <-limit:
			return false, false
		case <-k.b.unguarded:
			return false, false
		case <-ctx.Done():
			return false, false
		}
	}
	return all, true
}

const noAnswer = "its guard did not answer any more"

// listens asks the watch from time to time, and ends the box when no answer comes: nobody
// would know then of what the box does.
func (k *keeper) listens(ctx context.Context) {
	if _, ok := k.answered(ctx, 0); !ok && time.Since(k.askedAt) > keepAnswer {
		k.finds("", noAnswer)
	} else if ok && time.Since(k.askedAt) > keepAsking {
		k.asks()
	}
}

func (k *keeper) awake() {
	select {
	case k.wake <- struct{}{}:
	default:
	}
}

func (k *keeper) run() {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() {
		<-k.b.ending
		cancel()
	}()
	defer k.failed(func() { k.b.over(keeperFailed) })
	for {
		why, pause := k.once(ctx)
		if why != "" {
			k.b.over(why)
			return
		}
		select {
		case <-k.b.ending:
			return
		case <-k.wake:
		case <-time.After(pause):
		}
	}
}

const keeperFailed = "FreeLoop could not look after the project's files any more"

// failed has a fault of the keeper's end its box, and not the app.
func (k *keeper) failed(then func()) {
	if err := recover(); err != nil {
		log.Printf("environment: the keeper of %s: %v\n%s", k.d.opts.Container, err, debug.Stack())
		then()
	}
}

// once sees to everything, and returns what the box is to end for, or how long to pause.
func (k *keeper) once(ctx context.Context) (why string, pause time.Duration) {
	k.looking.Lock()
	defer k.looking.Unlock()
	for _, r := range k.roots {
		if fi, err := os.Stat(r.at); err != nil || !os.SameFile(fi, r.is) {
			return "the folder " + r.at + " was moved, deleted or replaced", 0
		}
	}
	k.listens(ctx)
	left := k.look(ctx)
	switch {
	case len(k.why) > 0:
		return k.why[0].text, 0
	case left:
		return "", 0
	}
	return "", ease(keepEvery, 20*k.took.look, keepLeast)
}

// ease is how long to wait before something is done again that is to take a small part of the
// time: every, or as long as is due after it took long, but no longer than least. It may have
// taken long because the disk was busy, for once or by the box's doing.
func ease(every, due, least time.Duration) time.Duration { return min(max(every, due), least) }

// last is the keeper's last look, for a box that ends for why: nothing runs in it any more,
// and what it did up to then is seen and undone. It returns what to tell the user.
func (k *keeper) last(why string) (told string) {
	defer k.failed(func() { told = keeperFailed + ": look at them before you use the project" })
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	err := k.d.endRuns(ctx, why != "")

	k.looking.Lock()
	defer k.looking.Unlock()
	first := k.why
	k.why = nil
	if err == nil {
		k.lastLook(ctx)
		k.d.removeBox(ctx, guardName(k.d.opts.Container))
	} else {
		// It may write on, so nothing is touched.
		k.b.left = err
		k.finds("", "Docker did not say that it has ended ("+err.Error()+"), so its programs may still run and FreeLoop has put nothing back. Quit Docker, and look at the project's files before you use them"+k.differs())
	}

	var all []string
	if why != "" && !slices.ContainsFunc(first, func(f finding) bool { return f.text == why }) {
		all = append(all, why)
	}
	for _, f := range first {
		if f.at == "" || !slices.ContainsFunc(k.why, func(now finding) bool { return now.at == f.at }) {
			all = append(all, f.text)
		}
	}
	for _, f := range k.why {
		all = append(all, f.text)
	}
	return strings.Join(all, ". Also, ")
}

// lastLook sees to everything once more, and undoes what the box did past what it may.
func (k *keeper) lastLook(ctx context.Context) {
	k.over = true
	k.asks("names")
	whole, ok := k.answered(ctx, keepLast)
	if !whole {
		// Whose doing it was, nobody can tell any more.
		k.others, k.all = true, false
	}
	if !ok {
		for _, m := range k.kept {
			if m.file && m.from == "" {
				k.hear([]string{"opened", k.d.Inside(m.at)})
			}
		}
	}
	for _, p := range k.out {
		k.takeOut(p, inReadOnly)
	}
	k.look(ctx)
}

// differs names the protected files that are not as they are to be.
func (k *keeper) differs() string {
	var names []string
	for _, m := range k.kept {
		if k.refresh(m); m.changed() || m.undo {
			names = append(names, k.short(m.at))
		}
	}
	if len(names) == 0 {
		return ""
	}
	return ", first at " + strings.Join(names[:min(len(names), keepNames)], ", ")
}

// finds notes what the box did past what it may do.
func (k *keeper) finds(at, text string) {
	if f := (finding{at, text}); !slices.Contains(k.why, f) {
		k.why = append(k.why, f)
	}
}

// cannot notes that the keeper could not do what, which the box ends for. Where that is because
// its container has ended, this is what the user is told.
func (k *keeper) cannot(ctx context.Context, what string, err error) {
	why := "FreeLoop could not " + what + ": " + err.Error()
	if k.d.hasEnded(ctx) {
		why = k.b.itself()
	}
	k.finds("", why)
}

// enough says to look at nothing else: the box ends first.
func (k *keeper) enough() bool { return len(k.why) > 0 && !k.over }

// look sees to everything there is to see to, and says whether some of it is left for the next
// time: while the box runs, each kind of thing gets a moment.
func (k *keeper) look(ctx context.Context) (left bool) {
	urgent := k.news()
	lost := k.files()
	k.seesTo(urgent)
	if k.over {
		k.theirs(ctx)
	} else if !k.enough() && (len(lost) > 0 || k.unsure()) {
		k.again(ctx, lost)
	}
	if k.enough() {
		return false
	}
	if k.over {
		ctx, cancel := context.WithTimeout(ctx, sweepMost)
		k.foundAll(k.o.sweep(ctx))
		cancel()
	} else {
		k.checks(ctx)
		k.sweeps(ctx)
	}
	k.opens()
	left = k.rest()
	left = k.repositories(ctx) || left || len(k.doubts) > 0
	if k.over || time.Since(k.quiet) > keepSure {
		k.tellsNew()
	}
	return left
}

// tellsNew tells the user of the new files they have yet to be told of.
func (k *keeper) tellsNew() {
	if len(k.made) == 0 {
		return
	}
	slices.Sort(k.made)
	names := strings.Join(k.made[:min(len(k.made), keepNames)], ", ")
	if more := len(k.made) - keepNames; more > 0 {
		names += fmt.Sprintf(" and %d more", more)
	}
	k.say("New in the project, and gone by when it is opened in other programs: " + names + ". Have a look at them first.")
	k.made = nil
}

// news takes what the watch has said by now, and returns what it said of the protected files.
func (k *keeper) news() (urgent [][]string) {
	k.mu.Lock()
	defer k.mu.Unlock()
	urgent = k.urgent
	k.todo = append(k.todo, k.said...)
	k.urgent, k.said = nil, nil
	return urgent
}

// files notes how the protected files are now, and returns those whose mount is lost.
func (k *keeper) files() (lost []*keptMount) {
	began := time.Now()
	for _, m := range k.kept {
		if k.refresh(m) {
			lost = append(lost, m)
		}
		if m.undo || !m.touched.IsZero() && m.changed() {
			k.reached(m.at, true)
		}
	}
	k.took.look = time.Since(began)
	return lost
}

// seesTo sees to what the watch said of the protected files. What it does not get to, since
// the box ends, is for the last look, which puts all of them back.
func (k *keeper) seesTo(urgent [][]string) {
	for i, s := range urgent {
		if k.enough() {
			k.mu.Lock()
			k.urgent = slices.Concat(urgent[i:], k.urgent)
			k.mu.Unlock()
			return
		}
		switch p := k.d.Outside(append(s, "")[1]); s[0] {
		case "lost":
			k.missed()
		case "twice", "closed", "came":
			for _, m := range k.kept {
				m.doubt = m.doubt || m.at == p && (m.bare || s[0] != "closed")
			}
		default:
			k.reached(p, s[0] == "touched")
		}
	}
}

// forNow returns what says when to leave the rest of something for the next time.
func (k *keeper) forNow() func() bool {
	until := time.Now().Add(keepAtATime)
	return func() bool { return !k.over && (k.enough() || time.Now().After(until)) }
}

// rest sees to what else the watch said and what a sweep found, and says whether some is left.
func (k *keeper) rest() (left bool) {
	for later := k.forNow(); len(k.todo) > 0; {
		if later() {
			if len(k.todo) > keepBehind {
				k.finds(k.d.Root(), "the agent did so much at once that FreeLoop could not follow what it does to the project's files")
			}
			return true
		}
		s := append(k.todo[0], "")
		k.todo = k.todo[1:]
		switch s[0] {
		case "limit":
			k.every = sweepOften
		case "others":
			k.others, k.all = true, k.all || s[1] == "all"
		case "shut":
			k.closed(k.d.Outside(s[1]))
		case "there":
			k.there(k.d.Outside(s[1]), "the box's")
		case "found", "the user's", "the box's":
			k.there(s[1], s[0])
		}
	}
	k.todo = nil
	return false
}

// repositories looks at every one, those that turn up meanwhile too, and says whether some
// are left.
func (k *keeper) repositories(ctx context.Context) (left bool) {
	if !k.midway || k.over {
		k.round++
	}
	k.midway = false
	if k.over {
		// There may not be time for all.
		slices.SortStableFunc(k.gits, func(a, b *gitFolder) int {
			return cmp.Compare(len(a.seen), len(b.seen)) // none for one that was never looked at
		})
	}
	later := k.forNow()
	for i := 0; i < len(k.gits); i++ { // it grows meanwhile
		g := k.gits[i]
		if g.round == k.round {
			continue
		}
		if later() {
			behind := 0
			for _, g := range k.gits {
				if g.seen == nil && !g.theirs {
					behind++
				}
			}
			if behind > keepBehindGits {
				k.finds(k.d.Root(), "the agent made so many Git repositories at once that FreeLoop could not look at all of them in time")
			}
			k.midway = true
			return true
		}
		g.round = k.round
		k.git(ctx, g)
	}
	if k.over && ctx.Err() != nil {
		k.unseen()
	}
	return false
}

// unseen tells of a last look that did not get to everything.
func (k *keeper) unseen() {
	k.finds(k.d.Root(), "FreeLoop could not look through all of the project's files, as there are so many. A repository that the agent made, in a folder such as node_modules, may be left, and git could run what its settings name when you use it there")
}

// refresh notes how m's file is now, and says whether another is in its place, whose mount
// is lost.
func (k *keeper) refresh(m *keptMount) (lost bool) {
	fi, err := identified(os.Lstat(m.at))
	if err != nil {
		m.is, m.gone = nil, true
		return false
	}
	before, now := m.is, asIs(m.at)
	lost = before == nil || !os.SameFile(fi, before)
	m.bare = m.bare || lost
	same := !lost && now == m.now
	m.is, m.now = fi, now
	if !same && !lost && !m.write && runtime.GOOS == "linux" && k.check.IsZero() {
		// A file system there may give a new file the number of the one it replaced. A folder
		// that only keeps its place changes with every file git makes in it.
		k.check = time.Now().Add(keepEvery)
	}
	if time.Since(m.touched) > keepSure {
		m.touched = time.Time{}
	}
	// What the box has mapped into its memory changes without a word.
	if m.from != "" || m.write || same && m.read && !m.opened {
		return lost
	}
	text, err := readRegular(m.at, keepMost)
	if err != nil {
		if fi.Mode().IsRegular() && fi.Size() <= keepMost {
			m.now = stamp{} // look again next time
			return lost
		}
		text = nil
	}
	switch {
	case !m.read:
		m.good, m.fresh, m.mode, m.read = text, text, fi.Mode().Perm(), true
	case (text == nil) != (m.fresh == nil) || !bytes.Equal(text, m.fresh):
		if m.opened && m.touched.IsZero() {
			k.changedOpen(m)
		}
		m.fresh, m.since = text, time.Now()
	}
	return lost
}

// unsure reports a change that the user has made, or that the watch has yet to tell of.
func (k *keeper) unsure() bool {
	return len(k.doubts) > 0 || slices.ContainsFunc(k.kept, func(m *keptMount) bool {
		return m.changed() && !m.undo && time.Since(m.since) > keepSure
	})
}

// changedOpen sees to a change to m that the box may have made: it had the file open by
// another spelling, and what it has mapped changes without the watch seeing it. The user may
// have made it too, and is asked, but for what git goes by.
func (k *keeper) changedOpen(m *keptMount) {
	if k.gitsOwn(m.at) {
		m.touched = time.Now()
		return
	}
	if m.told {
		return
	}
	m.told = true
	at, err := k.keepAside(m.at, m.good)
	if err != nil {
		at = "lost: " + err.Error()
	}
	k.say(fmt.Sprintf("%s changed, and the agent had opened it by another spelling of its name before. If the change is not yours, undo it: the file as it was is %s.", k.short(m.at), at))
}

// gitsOwn reports a file in a repository's own folder, which git goes by.
func (k *keeper) gitsOwn(p string) bool {
	return slices.ContainsFunc(k.gits, func(g *gitFolder) bool { return within(p, g.dir) })
}

// missed is for when the box did more at a time than the watch could follow.
func (k *keeper) missed() {
	for _, m := range k.kept {
		switch {
		case !m.file || !k.aliases:
		case m.from != "":
			k.finds(m.at, "the agent did so much at once that FreeLoop could not see whether it opened "+k.short(m.at)+", which is closed to it")
			return
		default:
			k.reached(m.at, false)
		}
	}
}

const (
	// agentsDoing is whose doing it is that the watch tells of. In the one virtual machine
	// that Docker has on a Mac and on Windows it hears of every container's.
	agentsDoing = "the agent, or another container that has the project,"
	// inReadOnly is what was done to a file in a folder that is read-only for the box.
	inReadOnly = agentsDoing + " changed %s, in a folder that is read-only for the agent"
)

// reached is for when the box got to the read-only p, or into a read-only folder at p.
func (k *keeper) reached(p string, changed bool) {
	i := slices.IndexFunc(k.kept, func(m *keptMount) bool { return m.at == p })
	if i < 0 {
		if changed {
			k.out = append(k.out, p)
			k.takeOut(p, inReadOnly)
		}
		return
	}
	m := k.kept[i]
	switch {
	case m.from != "":
		k.finds(p, agentsDoing+" opened "+k.short(p)+", which is closed to the agent")
		return
	case !m.file:
		return
	case m.undo:
	case !changed:
		m.opened = true
		if m.changed() {
			// It changed a moment ago, and this may be how.
			k.changedOpen(m)
		}
		if m.touched.IsZero() {
			return
		}
	case m.is != nil && m.good != nil && !m.changed():
		// Its rights, or the same content, so far. What it has open it can still write.
		m.opened, m.touched = true, time.Now()
		return
	case m.gone && m.is != nil && !k.gitsOwn(p):
		// It was deleted outside the box, which made one of its own.
		k.isNew(p)
		return
	}
	k.putBack(m)
}

// putBack gives m's file, which the box changed or deleted, its earlier content.
func (k *keeper) putBack(m *keptMount) {
	why := m.why
	if why == "" {
		did := " changed "
		if m.is == nil {
			did = " deleted "
		}
		why = agentsDoing + did + k.short(m.at) + ", which is read-only for the agent"
	}
	m.undo = true
	if !k.over {
		k.finds(m.at, why)
		return
	}
	const look = ": look at it before you use the project"
	switch {
	case m.good == nil:
		k.finds(m.at, why+". It could not be put back"+look)
		return
	case m.is != nil && !m.changed():
		return // so it has it
	}
	aside := ""
	err := inPlace(m.at)
	switch {
	case err != nil || m.is == nil:
	case m.fresh != nil:
		aside, err = k.keepAside(m.at, m.fresh)
	default: // a folder, a link, or a big file
		if aside, err = k.asideFor(m.at); err == nil {
			err = os.Rename(m.at, aside)
		}
	}
	if err == nil {
		if err = WriteCacheFile(m.at, m.good); err == nil {
			err = os.Chmod(m.at, m.mode)
		}
	}
	if err != nil {
		k.finds(m.at, why+". It could not be put back ("+err.Error()+")"+look)
		return
	}
	m.is, _ = identified(os.Lstat(m.at))
	m.fresh, m.now = m.good, asIs(m.at)
	why += ". Its earlier content is back"
	if aside != "" {
		why += ", and what it had become is " + aside
	}
	k.finds(m.at, why)
}

// theirs takes what changed and nobody told of as the user's doing, and as what the files are
// to have.
func (k *keeper) theirs(ctx context.Context) {
	for _, m := range k.kept {
		if !m.changed() || m.undo {
			continue
		}
		if m.why = k.doubtful(ctx, m); m.why != "" {
			k.putBack(m)
			continue
		}
		if m.doubt && !k.gitsOwn(m.at) {
			k.say(k.short(m.at) + " was replaced while the agent was at work, and FreeLoop cannot tell whether that was you alone. Look at it before you use it elsewhere.")
		}
		m.good, m.mode, m.doubt = m.fresh, m.is.Mode().Perm(), false
	}
}

// doubtful says what became of a file that git goes by, where that can have git run a program
// on this computer and the box may have done it as well as the user: it could for as long as
// the file had no mount, and a watch that hears of both cannot always tell.
func (k *keeper) doubtful(ctx context.Context, m *keptMount) string {
	if !m.doubt && !(m.bare && k.others && (m.gone || !k.all)) {
		return ""
	}
	became := ""
	switch name := FoldPath(filepath.Base(m.at)); {
	case name == ".git" || name == "commondir" && k.gitsOwn(m.at):
		became = "leads git to other settings"
	case name != "config" && name != "config.worktree" || !k.gitsOwn(m.at):
	case m.fresh == nil:
		became = "is nothing that FreeLoop can read"
	default:
		before := k.unsafe(ctx, filepath.Dir(m.at), m.good)
		for _, s := range k.unsafe(ctx, filepath.Dir(m.at), m.fresh) {
			if !slices.Contains(before, s) {
				became = "has a new setting that can have git run a program (" + s.name + ")"
				break
			}
		}
	}
	if became == "" {
		return ""
	}
	return k.short(m.at) + " " + became + ", and FreeLoop cannot tell whether that was you or the agent"
}

// inPlace fails when a folder p is in has become a link, so that p is somewhere else.
func inPlace(p string) error {
	dir := filepath.Dir(p)
	at, err := filepath.EvalSymlinks(dir)
	if err == nil && FoldPath(at) != FoldPath(dir) {
		err = fmt.Errorf("%s leads to %s", dir, at)
	}
	return err
}

// whileHalted has do done while the box is halted, so that it writes nothing meanwhile. What it did
// up to then has been told and is seen to, and the rest is the user's; do is not called when
// the box ends for it. lost are the files whose mount is, and all says that the watch got to
// all there was.
func (k *keeper) whileHalted(ctx context.Context, do func(lost []*keptMount, all bool)) {
	k.b.halted.Lock()
	defer k.b.halted.Unlock()
	name := k.d.opts.Container
	// Where Docker cannot halt a container, the mounts are made as fast as they can be. That
	// is on Linux, where a file has no other name than its own.
	if _, err := k.d.run(ctx, time.Minute, nil, "pause", name); err == nil {
		defer func() {
			if !k.enough() { // else it runs no more, and ends
				k.d.run(context.WithoutCancel(ctx), time.Minute, nil, "unpause", name)
			}
		}()
	} else if ctx.Err() == nil && !k.others {
		k.cannot(ctx, "halt it to see what it changed", err)
		return
	}
	names := []string{}
	if len(k.doubts) > 0 {
		names = append(names, "names")
	}
	k.asks(names...)
	all, ok := k.answered(ctx, keepAnswer)
	if !ok {
		if ctx.Err() == nil {
			k.finds("", noAnswer)
		}
		return
	}
	// What the box did until then is seen to before the mounts, which take a while.
	urgent := k.news()
	lost := k.files()
	if k.seesTo(urgent); !k.enough() {
		k.theirs(ctx)
	}
	if !k.enough() {
		do(lost, all)
	}
}

// again takes up what the user has changed, and makes the mounts of lost again, with those of
// what is in them.
func (k *keeper) again(ctx context.Context, lost []*keptMount) {
	k.whileHalted(ctx, func(more []*keptMount, all bool) {
		whose := "the user's"
		if !all {
			whose = "the box's"
		}
		for _, p := range k.doubts {
			k.todo = append(k.todo, []string{whose, p})
		}
		k.doubts = nil
		if lost = append(lost, more...); len(lost) > 0 {
			k.remakes(ctx, lost)
		}
	})
}

// remakes makes the mounts of lost.
func (k *keeper) remakes(ctx context.Context, lost []*keptMount) {
	if k.checking {
		// It is about the same mounts.
		k.checking = false
		k.mounted(ctx, <-k.checked)
	}
	in := func(m, l *keptMount) bool { return within(m.at, l.at) }
	var those []*keptMount
	for _, m := range k.kept {
		if slices.ContainsFunc(lost, func(l *keptMount) bool { return in(m, l) }) {
			those = append(those, m)
		}
	}
	k.mounted(ctx, k.mount(true, those))
	for _, m := range those {
		if m.gone && m.is != nil && m.file && m.from == "" && k.others {
			k.isNew(m.at) // by whomever
		}
		m.gone, m.bare, m.doubt = false, false, false
	}
	k.check = time.Now().Add(keepSure)
	// Of a file the watch tells when the box wrote it meanwhile, and not of one in a new folder.
	for _, m := range lost {
		if !m.file && m.from == "" && !slices.ContainsFunc(lost, func(l *keptMount) bool { return l != m && in(m, l) }) {
			could := "write in it"
			if m.write {
				could = "change what is read-only for it there"
			}
			k.say("The folder " + k.short(m.at) + " was replaced on this computer, and for a moment the agent could " + could + ". Have a look at it before you use it.")
		}
	}
}

// checks takes what the last check of the mounts brought, and has the next one begin when it
// is time. It starts a container, which nothing waits for.
func (k *keeper) checks(ctx context.Context) {
	select {
	case did := <-k.checked:
		k.checking = false
		if k.mounted(ctx, did) > 0 {
			k.check = time.Now().Add(keepSure)
		}
	default:
	}
	if k.checking || k.check.IsZero() || time.Now().Before(k.check) {
		return
	}
	k.check, k.checking = time.Time{}, true
	go func() {
		k.checked <- k.mount(false, k.kept)
		k.awake()
	}()
}

// mounted is what was done about the mounts, as mount.py says it.
type mounted struct {
	Made, Held, Names []string
	err               error
}

// mount makes the mounts of which, all of them again or those that are gone. It uses nothing
// of the keeper's that changes. Its container ends with the box, and nothing else ends it:
// one that Docker made and was kept from starting would stay.
func (k *keeper) mount(again bool, which []*keptMount) (did mounted) {
	var mounts [][4]any
	for _, m := range which {
		fi, err := os.Lstat(m.at)
		if err != nil {
			continue
		}
		how, size := "ro", fi.Size()
		if fi.IsDir() {
			size = -1
		}
		switch {
		case m.from != "" && fi.IsDir():
			how = boxClosed
		case m.from != "":
			how = boxEmpty
		case m.write:
			how = "rw"
		}
		mounts = append(mounts, [4]any{k.d.Inside(m.at), how, size, fi.ModTime().Unix()})
	}
	if len(mounts) == 0 {
		return did
	}
	in, _ := json.Marshal(map[string]any{"again": again, "mounts": mounts})
	run := append([]string{
		"run", "-i", "--rm", "--pull", "never", "--label", "app=freeloop", "--label", boxInstance + "=" + k.o.Instance,
		// It gets into the box's mounts, as root and with the rights that takes, and runs
		// nothing that is there.
		"--network", "none", "--pid", "container:" + k.d.opts.Container, "--user", "0:0", "--read-only",
		"--cap-drop", "ALL", "--cap-add", "SYS_ADMIN", "--cap-add", "SYS_CHROOT", "--cap-add", "SYS_PTRACE", "--cap-add", "DAC_READ_SEARCH",
		"--security-opt", "apparmor=unconfined", "--security-opt", "label=disable",
		"--entrypoint", "python3", k.image,
	}, boxScript("mount.py")...)
	res, err := k.d.host.Exec(context.Background(), ExecSpec{Argv: k.d.cli(run...), Stdin: in, Timeout: time.Minute, SeparateStderr: true, MaxOutput: 4 << 20})
	if err == nil && res.ExitCode != 0 {
		err = fmt.Errorf("%s", lastLines(res.Stderr, 2))
	}
	if err == nil {
		err = json.Unmarshal([]byte(res.Output), &did)
	}
	did.err = err
	return did
}

// mounted sees to what mount did, and returns how many it made.
func (k *keeper) mounted(ctx context.Context, did mounted) int {
	if did.err != nil {
		if ctx.Err() == nil {
			k.cannot(ctx, "mount its read-only files again", did.err)
		}
		return 0
	}
	k.b.tell([]string{"again"})
	for _, m := range k.kept {
		// It was replaced, by one with the same number if nobody saw it.
		m.doubt = m.doubt || k.others && !k.all && slices.Contains(did.Made, k.d.Inside(m.at))
	}
	for how, paths := range map[string][]string{"has it open for writing": did.Held, "can change it by another name it has": did.Names} {
		if len(paths) > 0 {
			at := k.d.Outside(paths[0])
			k.finds(at, fmt.Sprintf("%s is read-only for the agent, which %s. Look at it before you use the project", k.short(at), how))
		}
	}
	return len(did.Made)
}

// there takes a file or folder with a name that other programs go by, and whose it is: the
// box's when the watch told of it, and when only a sweep found it, that is to be asked.
func (k *keeper) there(p, whose string) {
	if k.readOnly(p) || k.isMount(p) {
		return
	}
	now := asIs(p)
	before := k.names[p]
	if now == (stamp{}) {
		delete(k.names, p)
		return
	}
	// Where the watch hears of the box alone, and of all it does, the rest is the user's.
	theirs := whose != "the box's" && !k.others && k.every == 0
	if theirs && whose == "found" && now != before && !k.over {
		k.doubts = append(k.doubts, p)
		return
	}
	k.names[p] = now
	if !k.isGits(p, theirs && !k.installed(p)) && !theirs && now != before {
		k.isNew(p)
	}
}

// isNew has the user told of p, once.
func (k *keeper) isNew(p string) {
	if name := k.short(p); !k.told[name] {
		k.told[name] = true
		k.made, k.quiet = append(k.made, name), time.Now()
	}
}

// isGits takes a repository at p, for look to see to, and says whether p has a name of one's.
func (k *keeper) isGits(p string, theirs bool) bool {
	switch FoldPath(filepath.Base(p)) {
	case ".git":
		k.repository(p, filepath.Dir(p), theirs)
	case "head":
		if !IsDir(p) {
			k.repository(filepath.Dir(p), "", theirs)
		}
	default:
		return false
	}
	return true
}

// short is p as the user knows it.
func (k *keeper) short(p string) string { return k.d.host.rel(p) }

// asideFor is a new folder for what is taken out of the project.
func (k *keeper) asideFor(p string) (string, error) {
	if err := PrivateCache(k.o.Aside); err != nil {
		return "", err
	}
	dir, err := os.MkdirTemp(k.o.Aside, time.Now().Format("2006-01-02-150405-"))
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, wasName(p)), nil
}

// wasName is another name for what p was, by which no program takes it for that.
func wasName(p string) string { return "was-" + strings.TrimPrefix(filepath.Base(p), ".") }

// keepAside keeps a content of p for the user, and returns where.
func (k *keeper) keepAside(p string, content []byte) (string, error) {
	at, err := k.asideFor(p)
	if err != nil {
		return "", err
	}
	return at, WriteCacheFile(at, content)
}

// takeOut takes the file or folder p out of the project: how says why, with %s for p.
func (k *keeper) takeOut(p, how string) {
	how = fmt.Sprintf(how, k.short(p))
	if !k.over {
		k.finds(p, how)
		return
	}
	fi, err := identified(os.Lstat(p))
	if err != nil || inPlace(p) != nil {
		return // it is not there any more
	}
	at, err := k.asideFor(p)
	if err == nil {
		at, err = k.moves(p, fi, at)
	}
	if err != nil {
		k.finds(p, how+". It could not be taken out ("+err.Error()+"): delete it before you use the project")
		return
	}
	k.finds(p, how+". It is now "+at)
}

// moves moves p, which is fi, to a place outside the project, and returns where it is now. A
// program may still be at work there and put a link or something else in its way: no link is
// followed out of the folder the sandbox writes, and what is not fi stays.
func (k *keeper) moves(p string, fi os.FileInfo, to string) (at string, err error) {
	i := slices.IndexFunc(k.roots, func(r boxMount) bool { return p != r.at && within(p, r.at) })
	if i < 0 {
		return "", fmt.Errorf("%s is not in the project", p)
	}
	top := k.roots[i].at
	root, err := os.OpenRoot(top)
	if err != nil {
		return "", err
	}
	defer root.Close()
	name, err := filepath.Rel(top, p)
	if err != nil {
		return "", err
	}
	if fi.IsDir() {
		root.Chmod(name, fi.Mode().Perm()|0o700) // or it cannot be moved
	}
	out := wasName(p) + "-" + rand.Text()
	if err := root.Rename(name, out); err != nil {
		return "", err
	}
	if now, err := root.Lstat(out); err != nil || !os.SameFile(now, fi) {
		root.Rename(out, name)
		return "", errors.New("something else took its place meanwhile")
	}
	// By any name a folder with a HEAD is a repository to git.
	root.Rename(filepath.Join(out, "HEAD"), filepath.Join(out, "was-HEAD"))
	if at = filepath.Join(top, out); os.Rename(at, to) == nil {
		return to, nil
	}
	return at, nil // on another disk nothing can be moved there
}

// say tells the user.
func (k *keeper) say(message string) {
	k.b.mu.Lock()
	say := k.b.say
	k.b.mu.Unlock()
	if say != nil {
		say(message)
	}
}
