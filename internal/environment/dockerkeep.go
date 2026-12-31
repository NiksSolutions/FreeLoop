package environment

import (
	"context"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"runtime"
	"slices"
	"time"
)

// What is read-only in a user's container (ENV-005) is mounted so, which does not hold any
// more than it does in a box: it goes by the file's name, and the mount goes with the file
// when something on this computer replaces it (boxkeep.go). So such a container has a guard
// and a keeper too. They look after what is read-only and nothing else, and the container is
// stopped and never removed, as it has the agent's login in it.

// keeps is what is looked after in a user's container, in the terms of a box.
func (d *Docker) keeps() *BoxOptions {
	o := *d.opts.Keep
	o.Confinement = Confinement{Write: []string{d.Root()}, Repositories: d.opts.Repositories}
	for _, m := range d.opts.Mounts {
		o.Confinement.Write = append(o.Confinement.Write, filepath.Clean(m))
	}
	for _, p := range d.opts.ReadOnly {
		o.Confinement.Protected = append(o.Confinement.Protected, filepath.Clean(p))
	}
	o.Confinement.NoMove = d.inPlace()
	return &o
}

// inPlace are the folders that are mounted on themselves, which keeps them where they are:
// moved aside, edited and moved back, a repository would have other settings. Those that are a
// mount of their own already stay without.
func (d *Docker) inPlace() []string {
	own := slices.Concat(d.opts.Mounts, d.opts.ReadOnly)
	var out []string
	for _, r := range d.opts.Repositories {
		for _, dir := range append([]string{r}, outer(r)...) {
			if d.mounts(dir) && !slices.Contains(out, dir) && !slices.ContainsFunc(own, func(m string) bool { return filepath.Clean(m) == dir }) {
				out = append(out, dir)
			}
		}
	}
	slices.Sort(out)
	return out
}

// mounts reports a path in a folder that is shared with the container.
func (d *Docker) mounts(p string) bool {
	return slices.ContainsFunc(append([]string{d.Root()}, d.opts.Mounts...), func(m string) bool { m = filepath.Clean(m); return p != m && within(p, m) })
}

// keptBy is the box that looks after d's container, or did last: d's own, or that of the one
// before d. It is nil where there was none.
func (d *Docker) keptBy() *box {
	if d.box == nil && d.opts.Keep != nil && d.opts.Keep.Before != nil {
		return d.opts.Keep.Before.box
	}
	return d.box
}

// mustKeep says that a container that cannot be looked after does not start. Nobody has tried
// whether one can be on Windows, where they worked without it.
var mustKeep = runtime.GOOS != "windows"

// unkept is why a container cannot be looked after, whatever is in it.
type unkept struct{ error }

// takesUp has d go on with its container, in state, when that runs and is looked after, and
// returns its state then. One that runs without is stopped first, as the app leaves one when it
// does not end well: nobody knows what is on its way in there.
func (d *Docker) takesUp(ctx context.Context, state string) (string, error) {
	b, before := d.keptBy(), d.opts.Keep.Before
	d.opts.Keep.Before = nil
	switch {
	case before != nil && before.opts.Box != nil: // the environment was a sandbox until now
		return "", before.stopBox(ctx)
	case b != nil && b.running() && state != "exited" && state != "created": // or halted for a moment, or Docker is slow to say
		d.box = b
		b.hears(d.opts.Keep.Say, d.opts.Keep.Ended)
		return "running", nil
	case b != nil:
		b.halt() // one that is ending has put everything back then
	case before != nil && !mustKeep:
		return state, nil // it has none here
	}
	if state == "" || state == "created" || state == "exited" {
		return state, nil
	}
	_, err := d.run(ctx, time.Minute, nil, "stop", "-t", "2", d.opts.Container)
	if err == nil && b == nil {
		d.opts.Keep.Say("This session's container had run on after FreeLoop ended, without anything looking after what is read-only in it, so it was stopped first. Look at the project's .git/config and .git/hooks before you use Git there.")
	}
	return "exited", err
}

// looksAfter has start start the container, with what is read-only in it looked after from
// before that on: what an agent left in the container may run as soon as it starts.
func (d *Docker) looksAfter(ctx context.Context, start func() error) error {
	o := d.opts.Keep
	if o == nil {
		return start()
	}
	live, stop := context.WithCancel(context.WithoutCancel(ctx))
	b := newBox("container", "", stop)
	d.box = b
	started, err := d.guarded(ctx, live, start)
	if err == nil {
		b.hears(o.Say, o.Ended)
		go b.keeper.run()
		return nil
	}
	b.halt()
	if started {
		// Its guard may have ended before it began, and then nobody has stopped it.
		if left := d.endRuns(context.WithoutCancel(ctx), true); left != nil {
			return fmt.Errorf("%w, and it could not be stopped: %w", err, left)
		}
	}
	var why unkept
	switch {
	case !errors.As(err, &why):
		return err
	case mustKeep || ctx.Err() != nil:
		return fmt.Errorf("what is read-only in the container cannot be looked after: %w", why.error)
	}
	d.box = nil
	o.Say("FreeLoop could not look after what is read-only in this session's container (" + why.Error() + "). Look at the project's .git/config and .git/hooks before you use Git there, or use the Sandbox instead.")
	if !started {
		return start()
	}
	_, err = d.run(ctx, 2*time.Minute, nil, "start", d.opts.Container)
	return err
}

// guarded is looksAfter up to when the container runs with its mounts, and says whether start
// was called. The box ends when it fails.
func (d *Docker) guarded(ctx, live context.Context, start func() error) (started bool, err error) {
	b := d.box
	k, err := d.guard(ctx, live)
	if err != nil {
		return false, unkept{err}
	}
	b.has(k)
	b.hears(d.opts.Keep.Say, nil)
	if err := start(); err != nil {
		return true, err
	}
	// The box ends with the container.
	ended, err := d.host.Spawn(live, SpawnSpec{Argv: d.cli("wait", d.opts.Container)})
	if err != nil {
		return true, unkept{err}
	}
	go func() {
		io.Copy(io.Discard, ended.Stdout())
		ended.Wait()
		b.over("something other than FreeLoop stopped it")
	}()
	return true, k.begins(ctx)
}

// begins makes the mounts of a user's container that has just started. Those Docker makes are
// of what was read-only when the container was created.
func (k *keeper) begins(ctx context.Context) error {
	k.looking.Lock()
	defer k.looking.Unlock()
	if !k.b.running() {
		return errors.New("it ended")
	}
	k.seesTo(k.news())
	k.rest() // what the watch hears of
	if !k.enough() {
		k.whileHalted(ctx, func([]*keptMount, bool) {
			did := k.mount(true, k.kept)
			did.Names = nil // the user gave it that one
			k.mounted(ctx, did)
		})
	}
	switch {
	case ctx.Err() != nil:
		return ctx.Err()
	case k.enough() && k.why[0].at == "":
		return unkept{errors.New(k.why[0].text)}
	case k.enough():
		return errors.New(k.why[0].text)
	case !k.b.running():
		return errors.New("it ended")
	}
	return nil
}

// guard starts the guard of a user's container that does not run yet, and returns its keeper.
// It is there when it has seen what another container of the app's did.
func (d *Docker) guard(ctx, live context.Context) (*keeper, error) {
	o := d.keeps()
	uid, gid, err := d.boxUser(ctx)
	if err != nil {
		return nil, err
	}
	image, err := d.ensureGuard(ctx, o.Base, func() {
		if d.imageID(ctx, o.Base) == "" {
			o.Say("Downloading what looks after this container's read-only files, about 450 MB. That takes a few minutes, once.")
		}
	})
	if err != nil {
		return nil, err
	}
	mounts, err := o.Confinement.boxMounts("", "")
	if err != nil {
		return nil, err
	}
	for _, p := range o.Confinement.Protected {
		if d.mounts(p) && Exists(p) && !slices.ContainsFunc(mounts, func(m boxMount) bool { return !m.write && within(p, m.at) }) {
			return nil, fmt.Errorf("%s is somewhere else than its name says", p)
		}
	}
	watch := d.boxWatch(o, mounts)
	remove, err := d.probe(&watch)
	if err != nil {
		return nil, err
	}
	defer remove()
	d.removeBox(ctx, guardName(d.opts.Container))
	ctx, cancel := context.WithTimeout(ctx, boxWait)
	defer cancel()
	if err := d.runGuard(ctx, live, d.guardArgs(o, image, uid, gid), watch, d.box.feeds, nil); err != nil {
		return nil, err
	}
	probe := []string{"run", "--rm", "--pull", "never", "--label", "app=freeloop", "--label", boxInstance + "=" + o.Instance,
		"--network", "none", "--cap-drop", "ALL", "--security-opt", "no-new-privileges", "--user", fmt.Sprintf("%d:%d", uid, gid)}
	for _, m := range mounts {
		probe = append(probe, "--mount", m.arg(d.Inside))
	}
	if err := d.checkBox(ctx, append(probe, "--entrypoint", "/bin/sh", image), mounts, watch); err != nil {
		return nil, err
	}
	return newKeeper(d, d.box, o, image, mounts, swept{}), nil
}

// feeds gives a guard that relays nothing what the watch in it reads, until it ends.
func (b *box) feeds(guard Process) {
	go func() {
		for {
			select {
			case line := <-b.given:
				if _, err := guard.Stdin().Write(line); err != nil {
					return
				}
			case <-b.unguarded:
				return
			}
		}
	}()
	io.Copy(io.Discard, guard.Stdout())
}
