package environment

import (
	"cmp"
	"context"
	"crypto/rand"
	"encoding/hex"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"
)

// keptDocker is a user's container for the repository at root, looked after.
func keptDocker(t *testing.T, root string) *testBox {
	t.Helper()
	var b [3]byte
	rand.Read(b[:])
	tb := &testBox{root: root}
	at := func(p string) string { return filepath.Join(root, filepath.FromSlash(p)) }
	d, err := NewDocker(DockerOptions{
		Container: "freeloop-test-" + hex.EncodeToString(b[:]), Root: root, Image: "alpine:3.20", Guard: denyGuard{},
		ReadOnly:     []string{at(".freeloop") + "/", at(".git/config"), at(".git/config.worktree"), at(".git/hooks") + "/"},
		Repositories: []string{at(".git")},
		Keep: &BoxOptions{
			Base: testBase, Instance: "test", Aside: filepath.Join(filepath.Dir(root), "aside"), Say: tb.says(t),
			Ended: func(why string) {
				tb.mu.Lock()
				defer tb.mu.Unlock()
				tb.ended = append(tb.ended, why)
			},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { RemoveContainer(context.Background(), d.opts.Container) })
	tb.Docker = d
	return tb
}

// again is another start of tb's container by the same app.
func (tb *testBox) again(t *testing.T) *testBox {
	t.Helper()
	next := keptDocker(t, tb.root)
	next.opts.Container, next.opts.Keep.Before = tb.opts.Container, tb.Docker
	return next
}

// state is what Docker says of container name, "" when there is none.
func stateOf(name string) string {
	docker, _ := FindDocker()
	state, _ := inspect(context.Background(), docker, name, "")
	return state
}

// ENV-005: what is read-only in a user's container stays so when the user changes it, and a
// repository stays in its place. When something got past that the container is stopped and the
// file is as it was, and the container is there again with all that is in it.
func TestDockerKeepsWhatIsReadOnly(t *testing.T) {
	root := repository(t)
	t.Parallel()
	b := keptDocker(t, root)
	began := time.Now()
	if did, err := b.Start(t.Context()); err != nil || did != "created the container from alpine:3.20" {
		t.Fatalf("start did %q, %v", did, err)
	}
	t.Logf("started after %v", time.Since(began).Round(100*time.Millisecond))
	defer b.Stop(context.Background())
	b.sh(t, "echo mine > ~/login")
	for _, command := range []string{
		"mv .git other", "echo x >> .git/config", "touch .git/hooks/x", "touch .freeloop/x",
		"echo x >> .GIT/config", "touch .GIT/HOOKS/x", "touch .FREELOOP/x",
	} {
		if res, _ := b.Exec(t.Context(), ExecSpec{Command: command}); res.ExitCode == 0 {
			t.Errorf("%s: %s", command, res.Output)
		}
	}
	b.sh(t, "echo note > .git/note && mkdir -p sub && echo x > sub/a")

	// The user's git replaces the file, which takes its mount away.
	if out, err := exec.Command("git", "-C", root, "config", "user.name", "changed").CombinedOutput(); err != nil {
		t.Fatalf("git config: %s", out)
	}
	config := filepath.Join(root, ".git", "config")
	want, _ := os.ReadFile(config)
	if !b.waits(func() bool {
		res, _ := b.Exec(t.Context(), ExecSpec{Command: "grep -q changed .git/config && grep -q '/.git/config ro' /proc/self/mountinfo"})
		return res.ExitCode == 0
	}) {
		t.Fatal("the user's settings are not in the container, or not read-only there")
	}
	if len(b.ended) > 0 {
		t.Fatalf("it ended: %v", b.ended)
	}

	if _, err := os.Stat(filepath.Join(root, ".git", "CONFIG")); err == nil {
		b.Exec(t.Context(), ExecSpec{Command: "echo '# more' >> .git/CONFIG"})
		b.endedWith(t, "changed .git/config", "is back")
		if got, _ := os.ReadFile(config); string(got) != string(want) {
			t.Errorf("the settings are now %q", got)
		}
		if state := stateOf(b.opts.Container); state != "exited" {
			t.Errorf("the container is %q", state)
		}
		if _, err := b.Exec(t.Context(), ExecSpec{Command: "true"}); err == nil || !strings.Contains(err.Error(), "the container was stopped") {
			t.Errorf("a command in it: %v", err)
		}
	} else if err := b.Stop(t.Context()); err != nil {
		t.Fatal(err)
	}

	next := b.again(t)
	if did, err := next.Start(t.Context()); err != nil || did != "started the container" {
		t.Fatalf("the next start did %q, %v", did, err)
	}
	defer next.Stop(context.Background())
	if got := next.sh(t, "cat ~/login; true 2>/dev/null >> .git/config || echo read-only"); got != "mine\nread-only" {
		t.Errorf("the container has %q", got)
	}
	if err := next.Stop(t.Context()); err != nil {
		t.Error(err)
	}
	if state, guard := stateOf(b.opts.Container), stateOf(guardName(b.opts.Container)); state != "exited" || guard != "" {
		t.Errorf("after a stop the container is %q, and its guard %q", state, guard)
	}
	if len(next.said)+len(next.ended) > 0 {
		t.Errorf("said %q, ended %q", next.said, next.ended)
	}
}

// guardStandIn is a docker for what looks after the container c, which notes in the file calls
// what else it is asked. image, guard, mounts and probe are what it does for the image, the
// watch, its mounts and the look at what holds in the container, "" for what goes well.
func guardStandIn(t *testing.T, state, image, guard, mounts, probe string) (dir string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("the stand-in docker is a shell script")
	}
	dir = t.TempDir()
	if state != "" {
		os.WriteFile(filepath.Join(dir, "state"), []byte(state), 0o644)
	}
	os.WriteFile(filepath.Join(dir, "docker"), []byte(`#!/bin/sh
cd '`+dir+`'
tells() { echo "$given" | sed 's/.*"at":"\([^"]*\)".*/["there","\1\/inside"]/' >&2; }
answers() { while read -r ask; do echo "$ask" | sed 's/,"names"//' >&2; done; }
case "$*" in
info*) echo 'linux []'; exit ;;
"image inspect"*) `+cmp.Or(image, "echo id")+`; exit ;;
*watch.py*) read -r given; `+cmp.Or(guard, `echo '["ready"]' >&2; tells; answers`)+`; exit ;;
*mount.py*) `+cmp.Or(mounts, "echo '{}'")+`; exit ;;
*"probe: made"*) printf 'CapEff: 0\nNoNewPrivs: 1\n`+cmp.Or(probe, `project: seen\nproject: written\nprobe: made\n`)+`'; exit ;;
esac
echo "$*" >> calls
case "$1" in
inspect) cat state 2>/dev/null || exit 1 ;;
run|start) echo running > state ;;
stop|kill) echo exited > state ;;
wait) while [ "$(cat state)" = running ]; do sleep 0.02; done ;;
exec) echo a.txt ;;
esac
`), 0o755)
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	return dir
}

// guardedStandIn is the container c of a stand-in, and what was said of it.
func guardedStandIn(t *testing.T, noNetwork bool) (d *Docker, said *[]string) {
	t.Helper()
	root := Canonical(t.TempDir())
	put(t, root, map[string]string{".git/config": "[core]\n", "a.txt": "a\n"})
	said = &[]string{}
	says := func(s string) { *said = append(*said, s) }
	d, err := NewDocker(DockerOptions{
		Container: "c", Root: root, Image: "alpine:3.20", Guard: denyGuard{}, NoNetwork: noNetwork,
		ReadOnly: []string{filepath.Join(root, ".git", "config")}, Repositories: []string{filepath.Join(root, ".git")},
		Keep: &BoxOptions{Base: "node", Instance: "test", Aside: filepath.Join(root, "aside"), Say: says, Ended: func(why string) { says("ended: " + why) }},
	})
	if err != nil {
		t.Fatal(err)
	}
	return d, said
}

// didWhat are the first words of what a stand-in was asked, but for how the container is.
func didWhat(dir string) (did []string) {
	text, _ := os.ReadFile(filepath.Join(dir, "calls"))
	for line := range strings.Lines(string(text)) {
		if what, _, _ := strings.Cut(strings.TrimSpace(line), " "); slices.Contains([]string{"run", "start", "stop", "kill", "rm"}, what) && !strings.HasPrefix(line, "rm -f -v ") {
			did = append(did, what)
		}
	}
	return did
}

// Nothing starts in a container that cannot be looked after, a new one or one from before, and
// one that runs is stopped.
func TestDockerStartsNothingWithoutItsGuard(t *testing.T) {
	defer func(d time.Duration) { boxHears = d }(boxHears)
	boxHears = 200 * time.Millisecond
	const seen = `project: seen\nproject: written\nprobe: made\n`
	for name, c := range map[string]struct {
		image, guard, probe string
		noNetwork           bool
		why                 string
	}{
		"no guard":   {guard: "echo no more watches >&2; exit 1", why: "the container's guard did not start: no more watches"},
		"deaf":       {guard: `echo '["ready"]' >&2; answers`, why: "guard does not see what changes in this project's files, so"},
		"mute":       {guard: `echo '["ready"]' >&2; tells; cat > /dev/null`, why: "guard does not see what changes in this project's files, so"},
		"not shared": {probe: " ", why: "the container cannot see"},
		// Where each spelling of a folder's name is a folder of its own, as sshfs has it.
		"by path":     {probe: seen + `around: made\n`, why: "guard does not see what changes in this project's files when a folder's name is written in another case"},
		"no internet": {image: "exit 1", noNetwork: true, why: "an image that FreeLoop makes for this is not built yet"},
	} {
		for _, state := range []string{"", "exited", "running"} {
			dir := guardStandIn(t, state, c.image, c.guard, "", c.probe)
			d, said := guardedStandIn(t, c.noNetwork)
			if _, err := d.Start(t.Context()); err == nil || !strings.Contains(err.Error(), c.why) {
				t.Errorf("%s: the start of one that is %q came to %v", name, state, err)
			}
			want := map[string][]string{"running": {"stop"}}[state]
			if did := didWhat(dir); !slices.Equal(did, want) {
				t.Errorf("%s: docker did %v, for one that is %q", name, did, state)
			}
			for _, s := range *said {
				if state != "running" || !strings.Contains(s, "had run on") {
					t.Errorf("%s: said %q", name, s)
				}
			}
			if left, _ := filepath.Glob(filepath.Join(d.Root(), ".git", ".freeloop-probe-*")); len(left) > 0 {
				t.Errorf("%s: it left %v", name, left)
			}
		}
	}
}

// Where nobody has tried whether a container can be looked after, it starts all the same, and
// says so, but not one in which something is past what it may do.
func TestDockerStartsWithoutItsGuard(t *testing.T) {
	defer func(d time.Duration, must bool) { boxHears, mustKeep = d, must }(boxHears, mustKeep)
	boxHears, mustKeep = 200*time.Millisecond, false
	for name, c := range map[string]struct {
		guard, mounts, state string
		did                  []string
		why                  string
	}{
		"no guard, a new one":       {guard: "exit 1", did: []string{"run"}},
		"no guard, one from before": {guard: "exit 1", state: "exited", did: []string{"start"}},
		"no mounts, a new one":      {mounts: "echo not here >&2; exit 1", did: []string{"run", "stop", "kill", "start"}},
		"held open": {mounts: `echo "{\"held\": [\"$(cat ../at)\"]}"`, did: []string{"run", "stop", "kill"},
			why: ".git/config is read-only for the agent, which has it open for writing"},
	} {
		dir := guardStandIn(t, c.state, "", c.guard, c.mounts, "")
		d, said := guardedStandIn(t, false)
		os.WriteFile(filepath.Join(filepath.Dir(dir), "at"), []byte(filepath.Join(d.Root(), ".git", "config")), 0o644)
		_, err := d.Start(t.Context())
		if (err == nil) != (c.why == "") || err != nil && !strings.Contains(err.Error(), c.why) {
			t.Errorf("%s: the start came to %v", name, err)
		}
		if did := didWhat(dir); !slices.Equal(did, c.did) {
			t.Errorf("%s: docker did %v, want %v", name, did, c.did)
		}
		if told := strings.Contains(strings.Join(*said, ""), "could not look after what is read-only"); told != (c.why == "") {
			t.Errorf("%s: said %q", name, *said)
		}
		if c.why == "" && (d.box != nil || d.Ended()) {
			t.Errorf("%s: it goes by a guard that is not there", name)
		}
	}
}

// The guard's image is one of Docker's by another name, so offline it takes nothing but that,
// and where that is not there an older one does.
func TestDockerGuardsImage(t *testing.T) {
	name := guardImage("node").name()
	for what, c := range map[string]struct {
		has, older, build string
		noNetwork         bool
		want, why         string
	}{
		"there already":                  {has: name, want: name},
		"to be downloaded":               {want: name},
		"offline, with what it is of":    {has: "node", noNetwork: true, want: name},
		"offline, with an older one":     {older: "guard", noNetwork: true, want: "older-guard"},
		"offline, with a sandbox's":      {older: "base", noNetwork: true, want: "older-base"},
		"offline, with nothing":          {noNetwork: true, why: "start the session once with local-only mode off"},
		"not to be had, with an older":   {older: "guard", build: "exit 1", want: "older-guard"},
		"not to be had, without another": {build: "echo no such host; exit 1", why: "no such host"},
	} {
		dir := guardStandIn(t, "", `for name; do :; done; [ "$name" = '`+c.has+`' ] && echo id || exit 1`, "", "", "")
		script, _ := os.ReadFile(filepath.Join(dir, "docker"))
		os.WriteFile(filepath.Join(dir, "docker"), append(script, []byte(`
case "$*" in
"image ls"*freeloop.sandbox=`+cmp.Or(c.older, "none")+`) printf 'older-`+c.older+`\nolder-still\n' ;;
build*) cat > built; `+cmp.Or(c.build, ":")+` ;;
esac
`)...), 0o755)
		d, _ := guardedStandIn(t, c.noNetwork)
		got, err := d.ensureGuard(t.Context(), "node", func() {})
		if got != c.want || (err == nil) != (c.why == "") || err != nil && !strings.Contains(err.Error(), c.why) {
			t.Errorf("%s: %q, %v", what, got, err)
		}
		if IsFile(filepath.Join(dir, "built")) != (c.want == name && c.has != name || c.build != "") {
			t.Errorf("%s: built %v", what, IsFile(filepath.Join(dir, "built")))
		}
	}
}

// What an agent left in the container to begin with it finds nothing open while its mounts are
// made.
func TestDockerStartsHalted(t *testing.T) {
	root := repository(t)
	t.Parallel()
	b := keptDocker(t, root)
	if _, err := b.Start(t.Context()); err != nil {
		t.Fatal(err)
	}
	config := filepath.Join(root, ".git", "config")
	want, _ := os.ReadFile(config)
	b.sh(t, `rm /bin/sleep && printf '#!/bin/sh\n(while :; do echo "# more" >> %s; done) 2>/dev/null &\nexec busybox sleep "$@"\n' "$PWD/.git/config" > /bin/sleep && chmod 755 /bin/sleep`)
	if err := b.Stop(t.Context()); err != nil {
		t.Fatal(err)
	}
	next := b.again(t)
	if _, err := next.Start(t.Context()); err != nil {
		t.Fatal(err)
	}
	defer next.Stop(context.Background())
	if n := next.sh(t, "ps | grep -c '/bin/s[l]eep infinity'"); n == "0" {
		t.Error("what was left in the container did not begin with it")
	}
	time.Sleep(keepSure + 2*time.Second)
	if got, _ := os.ReadFile(config); string(got) != string(want) {
		t.Errorf("the settings are now %.200q", got)
	}
	if len(next.said)+len(next.ended) > 0 {
		t.Errorf("said %q, ended %q", next.said, next.ended)
	}
}

// A setup command that was cut off with its container runs again: the container is made anew.
func TestDockerSetsUpAgain(t *testing.T) {
	root := repository(t)
	t.Parallel()
	b := keptDocker(t, root)
	b.opts.Setup = "touch begun; sleep 60"
	started := make(chan error, 1)
	go func() { _, err := b.Start(t.Context()); started <- err }()
	for i := 0; !IsFile(filepath.Join(root, "begun")); i++ {
		if i > 1200 {
			t.Fatal("the setup did not begin")
		}
		time.Sleep(100 * time.Millisecond)
	}
	docker, _ := FindDocker()
	exec.Command(docker, "kill", guardName(b.opts.Container)).Run()
	if err := <-started; err == nil || !strings.Contains(err.Error(), "the setup command failed") {
		t.Errorf("the start came to %v", err)
	}
	if state := stateOf(b.opts.Container); state != "" {
		t.Errorf("a container that was not set up is %q", state)
	}
	next := b.again(t)
	next.opts.Setup = "echo in > /login"
	if did, err := next.Start(t.Context()); err != nil || did != "created the container from alpine:3.20, ran the setup command" {
		t.Fatalf("the next start did %q, %v", did, err)
	}
	defer next.Stop(context.Background())
	if got := next.sh(t, "cat /login"); got != "in" {
		t.Errorf("the container has %q", got)
	}
}

// A container that runs and is looked after goes on for whoever comes next, and one that runs
// without, as a crash leaves it, is stopped first.
func TestDockerTakesUpItsContainer(t *testing.T) {
	root := repository(t)
	t.Parallel()
	b := keptDocker(t, root)
	if _, err := b.Start(t.Context()); err != nil {
		t.Fatal(err)
	}
	defer b.Stop(context.Background())
	b.sh(t, "touch /tmp/here; (sleep 600 >/dev/null 2>&1 &)")
	runs := func(b *testBox) bool { return b.sh(t, "ps | grep -c ' sleep 600$' || true") == "1" }
	next := b.again(t)
	if did, err := next.Start(t.Context()); err != nil || did != "" {
		t.Fatalf("the next start did %q, %v", did, err)
	}
	if next.box != b.box || !runs(next) {
		t.Error("the container did not go on")
	}
	// Stopped by the one before too: it is the same.
	if err := b.Stop(t.Context()); err != nil || !next.Ended() || len(b.ended)+len(next.ended) > 0 {
		t.Errorf("stop: %v, ended %q %q", err, b.ended, next.ended)
	}

	docker, _ := FindDocker()
	if out, err := exec.Command(docker, "start", b.opts.Container).CombinedOutput(); err != nil {
		t.Fatalf("docker start: %s", out)
	}
	exec.Command(docker, "exec", "-d", b.opts.Container, "sleep", "600").Run()
	if out, err := exec.Command(docker, "pause", b.opts.Container).CombinedOutput(); err != nil {
		t.Fatalf("docker pause: %s", out)
	}
	last := keptDocker(t, root)
	last.opts.Container = b.opts.Container
	if did, err := last.Start(t.Context()); err != nil || did != "started the container" {
		t.Fatalf("the start of one that ran on did %q, %v", did, err)
	}
	defer last.Stop(context.Background())
	if runs(last) {
		t.Error("what was in a container that nobody looked after goes on")
	}
	if len(last.said) != 1 || !strings.Contains(last.said[0], "had run on after FreeLoop ended") {
		t.Errorf("said %q", last.said)
	}

	// Stopped by the user, it says so, and that alone when its mounts were just being checked.
	k := last.box.keeper
	k.looking.Lock()
	exec.Command(docker, "stop", "-t", "1", b.opts.Container).Run()
	k.mounted(t.Context(), k.mount(false, k.kept))
	k.looking.Unlock()
	const why = "something other than FreeLoop stopped it"
	if last.endedWith(t, why); len(last.ended) == 1 && last.ended[0] != why {
		t.Errorf("ended with %q", last.ended[0])
	}
}

// A file of git's that was not there has no mount, and one that turns up is seen all the same.
func TestDockerSeesWhatIsNew(t *testing.T) {
	root := repository(t)
	t.Parallel()
	b := keptDocker(t, root)
	if _, err := b.Start(t.Context()); err != nil {
		t.Fatal(err)
	}
	defer b.Stop(context.Background())
	b.Exec(t.Context(), ExecSpec{Command: "echo ../other > .git/commondir"})
	b.endedWith(t, "made .git/commondir", "It is now ")
	if Exists(filepath.Join(root, ".git", "commondir")) {
		t.Error("it is still there")
	}
	if state := stateOf(b.opts.Container); state != "exited" {
		t.Errorf("the container is %q", state)
	}
}

// A message that comes while a container is being stopped, and its files put back, starts it
// after that.
func TestDockerStartsAfterItsEnd(t *testing.T) {
	root := repository(t)
	t.Parallel()
	b := keptDocker(t, root)
	if _, err := b.Start(t.Context()); err != nil {
		t.Fatal(err)
	}
	defer b.Stop(context.Background())
	config, added := filepath.Join(root, ".git", "config"), filepath.Join(root, ".git", "commondir")
	want, _ := os.ReadFile(config)
	command := "echo ../other > .git/commondir"
	if Exists(filepath.Join(root, ".git", "CONFIG")) {
		command = "echo '# more' >> .git/CONFIG"
	}
	b.Exec(t.Context(), ExecSpec{Command: command})
	select {
	case <-b.box.ending:
	case <-time.After(20 * time.Second):
		t.Fatal("it did not end")
	}
	// Putting them back takes a while, as on a slow disk.
	looking := &b.box.keeper.looking
	looking.Lock()
	time.AfterFunc(3*time.Second, looking.Unlock)
	next := b.again(t)
	if did, err := next.Start(t.Context()); err != nil || did != "started the container" {
		t.Fatalf("the next start did %q, %v", did, err)
	}
	defer next.Stop(context.Background())
	if got, _ := os.ReadFile(config); string(got) != string(want) || Exists(added) {
		t.Errorf("the settings are now %q, and commondir is there: %v", got, Exists(added))
	}
	time.Sleep(time.Second)
	if next.sh(t, "echo on") != "on" || len(next.ended) > 0 {
		t.Errorf("the next one ended: %q", next.ended)
	}
	if b.mu.Lock(); len(b.said)+len(b.ended) != 1 {
		t.Errorf("said %q, ended %q", b.said, b.ended)
	}
	b.mu.Unlock()
}

// A session whose environment was a sandbox until now does not go on in that.
func TestDockerAfterASandbox(t *testing.T) {
	root := repository(t)
	t.Parallel()
	b := boxOptions(t, root)
	if _, err := b.Start(t.Context()); err != nil {
		t.Fatal(err)
	}
	defer b.Stop(context.Background())
	next := b.again(t)
	if did, err := next.Start(t.Context()); err != nil || did != "created the container from alpine:3.20" {
		t.Fatalf("the start did %q, %v", did, err)
	}
	defer next.Stop(context.Background())
	if got := next.sh(t, "cat /etc/alpine-release"); !strings.HasPrefix(got, "3.20") {
		t.Errorf("it runs in %q", got)
	}
	if !b.Ended() || len(b.ended)+len(next.said)+len(next.ended) > 0 {
		t.Errorf("the sandbox ended: %v, with %q; the container said %q, ended %q", b.Ended(), b.ended, next.said, next.ended)
	}
}

// A worktree's repository is elsewhere, and its own part of it leads there. All of that is as
// git made it, so nothing is found to be the agent's. The container writes this part and none of
// another worktree's, nor of one that the user makes while it runs. So does one that was made when
// it could write all of them, since its mounts are made again when it starts.
func TestDockerKeepsAWorktree(t *testing.T) {
	for name, before := range map[string]bool{"in a new container": false, "in one from before": true} {
		t.Run(name, func(t *testing.T) {
			root := repository(t)
			t.Parallel()
			at := func(name string) string { return filepath.Join(filepath.Dir(root), name) }
			git := func(args ...string) {
				t.Helper()
				if out, err := exec.Command("git", append([]string{"-C", root}, args...)...).CombinedOutput(); err != nil {
					t.Fatalf("git %v: %s", args, out)
				}
			}
			git("add", "main.go")
			git("-c", "user.email=a@b", "commit", "-qm", "one")
			git("worktree", "add", "-q", "-b", "tree", at("tree"))
			git("worktree", "add", "-q", "-b", "other", at("other"))
			common := filepath.Join(root, ".git")
			trees := filepath.Join(common, "worktrees")
			own := filepath.Join(trees, "tree")
			b := keptDocker(t, at("tree"))
			may := func(command string) {
				t.Helper()
				if res, err := b.Exec(t.Context(), ExecSpec{Command: command}); err != nil || res.ExitCode != 0 {
					t.Errorf("%s: %s %v", command, res.Output, err)
				}
			}
			b.opts.Mounts, b.opts.Repositories = []string{common}, []string{common, own}
			b.opts.ReadOnly = []string{filepath.Join(at("tree"), ".git"), filepath.Join(common, "config"), filepath.Join(common, "hooks") + "/", filepath.Join(own, "commondir")}
			if got := b.inPlace(); !slices.Equal(got, []string{trees, own}) {
				t.Errorf("stay in their place: %v", got)
			}
			if before {
				if _, err := b.Start(t.Context()); err != nil {
					t.Fatal(err)
				}
				in := b.Inside(filepath.Join(trees, "other"))
				may("touch " + in + "/x && rm " + in + "/x")
				if err := b.Stop(t.Context()); err != nil {
					t.Fatal(err)
				}
				was := b
				b = was.again(t)
				b.opts.Mounts, b.opts.ReadOnly, b.opts.Repositories = was.opts.Mounts, was.opts.ReadOnly, was.opts.Repositories
			}
			b.opts.Mounts, b.opts.ReadOnly = append(b.opts.Mounts, own), append(b.opts.ReadOnly, trees+"/")
			if got := b.inPlace(); len(got) > 0 {
				t.Errorf("a mount of its own twice: %v", got)
			}
			if _, err := b.Start(t.Context()); err != nil {
				t.Fatal(err)
			}
			defer b.Stop(context.Background())
			git("worktree", "add", "-q", "-b", "later", at("later"))
			in := "cd " + b.Inside(trees) + " && "
			commands := []string{"rm .git", "echo x > .git", in + "mv tree tree2", in + "mv ../worktrees ../w2", in + "echo x > tree/commondir", in + "mkdir new"}
			for _, tree := range []string{"other", "later"} {
				may(in + "test -f " + tree + "/commondir")
				for _, does := range []string{"echo x > %/commondir", "echo x > %/gitdir", "echo x > %/config.worktree", "mkdir %/rebase-merge", "rm %/index", "mv % moved"} {
					commands = append(commands, in+strings.ReplaceAll(does, "%", tree))
				}
			}
			for _, command := range commands {
				if res, _ := b.Exec(t.Context(), ExecSpec{Command: command}); res.ExitCode == 0 {
					t.Errorf("%s: %s", command, res.Output)
				}
			}
			may(in + "touch tree/index.lock && rm tree/index.lock && mkdir tree/new && echo x > tree/new/x && mv tree/new/x tree/x && rm tree/x && rmdir tree/new")
			may("echo x > new.go")
			time.Sleep(2 * time.Second)
			if err := b.Stop(t.Context()); err != nil {
				t.Error(err)
			}
			if len(b.said)+len(b.ended) > 0 {
				t.Errorf("said %q, ended %q", b.said, b.ended)
			}
			for tree, want := range map[string]string{"tree": "?? new.go\n", "other": "", "later": ""} {
				if out, err := exec.Command("git", "-C", at(tree), "status", "--porcelain").CombinedOutput(); err != nil || string(out) != want {
					t.Errorf("git status in %s: %s %v", tree, out, err)
				}
			}
		})
	}
}
