package environment

import (
	"archive/tar"
	"bytes"
	"context"
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"
)

// The images a box is made of (ENV-012). The app builds them on the user's computer, with
// nothing of a project's in them: one with the tools most projects need, which the guard runs
// from too, and on it, or on an image of the user's, one for each agent.

//go:embed box/agent.js box/codex.js box/mount.py box/watch.py
var boxFiles embed.FS

const (
	// boxRepository is where the images are among Docker's.
	boxRepository = "freeloop-sandbox"
	// boxHome is the home folder in a box, and boxLogin that of its agent's login.
	boxHome  = "/home/agent"
	boxLogin = "/login"
	// boxAgent starts the agent the image was made for.
	boxAgent = "/opt/freeloop/agent"
	// boxClosed and boxEmpty are a folder and a file with nothing in them.
	boxClosed = "/opt/freeloop/closed"
	boxEmpty  = "/opt/freeloop/empty"
	// boxShared has the library of the app's Node.js that an image may lack.
	boxShared = "/opt/freeloop/lib/shared"
	// boxTools are the packages a box has besides those of the image it is made from.
	boxTools = "jq less python3-pip python3-venv ripgrep rsync zip"
	// boxOf labels an image with what it is one of.
	boxOf = "freeloop.sandbox"
	// boxKept is how long an image that a newer one took the place of is kept.
	boxKept = "720h"
	// boxBuild is how long an image is given to be downloaded or built.
	boxBuild = 20 * time.Minute
)

// boxPath ends the PATH in a box: what is installed in the home folder, and the app's Node.js.
var boxPath = []string{boxHome + "/.local/bin", boxHome + "/go/bin", boxHome + "/.cargo/bin", boxHome + "/.gem/bin", "/opt/freeloop/bin"}

// boxImage is what an image is built from.
type boxImage struct {
	// of says what it is an image of. A new one of the same takes the place of an old one.
	of    string
	steps []string
	files map[string]string
}

var notInTag = regexp.MustCompile(`[^a-z0-9]+`)

// name is the image's, by which the same recipe is built once.
func (i boxImage) name() string {
	h := sha256.New()
	fmt.Fprintf(h, "%q", i.steps)
	for _, f := range slices.Sorted(maps.Keys(i.files)) {
		fmt.Fprintf(h, "%q%q", f, i.files[f])
	}
	slug := strings.Trim(notInTag.ReplaceAllString(strings.ToLower(i.of), "-"), "-")
	return boxRepository + ":" + slug[:min(len(slug), 60)] + "-" + hex.EncodeToString(h.Sum(nil)[:8])
}

// dockerfile has the label of i on what each step makes. Without BuildKit, as with Homebrew's
// Docker on a Mac, that is an image too, which stays when the last one is removed.
func (i boxImage) dockerfile() string {
	label := fmt.Sprintf("LABEL app=freeloop %s=\"%s\"", boxOf, strings.NewReplacer(`\`, `\\`, `"`, `\"`, `$`, `\$`).Replace(i.of))
	var b strings.Builder
	for _, step := range i.steps {
		b.WriteString(step + "\n")
		if strings.HasPrefix(step, "FROM ") {
			b.WriteString(label + "\n")
		}
	}
	return b.String()
}

// context is what docker build reads: a tar with the Dockerfile and the files it copies.
func (i boxImage) context() ([]byte, error) {
	var b bytes.Buffer
	w := tar.NewWriter(&b)
	files := map[string]string{"Dockerfile": i.dockerfile()}
	maps.Copy(files, i.files)
	for _, name := range slices.Sorted(maps.Keys(files)) {
		if err := w.WriteHeader(&tar.Header{Name: name, Mode: 0o755, Size: int64(len(files[name])), ModTime: time.Unix(0, 0)}); err != nil {
			return nil, err
		}
		if _, err := io.WriteString(w, files[name]); err != nil {
			return nil, err
		}
	}
	err := w.Close()
	return b.Bytes(), err
}

// runStep is a RUN step in the form that goes through no shell of the image's choosing.
func runStep(argv ...string) string {
	b, _ := json.Marshal(argv)
	return "RUN " + string(b)
}

func shellStep(lines ...string) string {
	return runStep("/bin/sh", "-ec", strings.Join(lines, "\n"))
}

// baseImage is the app's own, on base: Node.js on Debian, with git, Python and compilers.
func baseImage(base, relay string) boxImage {
	files := map[string]string{"relay.js": relay}
	for _, f := range []string{"agent.js", "codex.js"} {
		b, _ := boxFiles.ReadFile("box/" + f)
		files[f] = string(b)
	}
	return boxImage{of: "base", files: files, steps: []string{
		"FROM " + base,
		shellStep("apt-get update",
			"apt-get install -y --no-install-recommends "+boxTools,
			"mkdir -p /opt/freeloop/bin "+boxShared+" "+boxClosed, ": > "+boxEmpty, "ln -s /usr/local/bin/node /opt/freeloop/bin/node",
			"cp -L /usr/lib/*-linux-gnu/libatomic.so.1 "+boxShared),
		"COPY agent.js codex.js relay.js /opt/freeloop/",
	}}
}

// guardImage is what the guard of a user's container is made from: base and no more, which has
// Python. As one of the app's it goes when a newer one takes its place.
func guardImage(base string) boxImage {
	return boxImage{of: "guard", steps: []string{"FROM " + base}}
}

// agentImage is one with the agent's npm package on it, "" for none, that runs as uid and
// gid. It is on base, the app's own, or on an image of the user's, whose ID says which one
// has that name now.
func agentImage(base, pkg, image, imageID string, uid, gid int) boxImage {
	i := boxImage{of: imageOf(pkg, image)}
	var agent []string
	if pkg != "" {
		name := packageName(pkg)
		// In one step, so that npm's cache is in no layer of the image.
		agent = []string{runStep("/bin/sh", "-ec", strings.Join([]string{
			`npm install --global --prefix /opt/freeloop --no-audit --no-fund --no-update-notifier -- "$1"`,
			`node /opt/freeloop/agent.js "$2"`,
			`npm cache clean --force`,
		}, "\n"), "sh", pkg, name)}
	}
	if image == "" {
		i.steps = append([]string{"FROM " + base}, agent...)
	} else {
		i.steps = slices.Concat([]string{"FROM " + base + " AS freeloop"}, agent, []string{
			// The image may have no Node.js, or one for the project.
			shellStep("rm /opt/freeloop/bin/node", "cp /usr/local/bin/node /opt/freeloop/bin/",
				"mkdir -p /opt/freeloop/lib/node_modules", "cp -R /usr/local/lib/node_modules/npm /opt/freeloop/lib/node_modules/",
				"ln -sf ../lib/node_modules/npm/bin/npm-cli.js /opt/freeloop/bin/npm", "ln -sf ../lib/node_modules/npm/bin/npx-cli.js /opt/freeloop/bin/npx"),
			"FROM " + image,
			"LABEL freeloop.from=" + imageID,
			"USER 0:0",
			// What an agent uses whatever the project is, where the image can install it: an old
			// one's packages may be gone from the servers, which a server out of reach is not.
			shellStep("command -v apt-get >/dev/null || exit 0", "for try in 1 2 3; do",
				"  if { apt-get update && apt-get install -y --no-install-recommends "+boxTools+" ca-certificates curl git make procps python3 unzip; } > /tmp/said 2>&1; then rm /tmp/said; exit 0; fi",
				"  sleep 2", "done", "tail -n 5 /tmp/said",
				"if grep -qiE 'resolving|connect|timed out' /tmp/said; then exit 1; fi"),
			"COPY --from=freeloop /opt/freeloop /opt/freeloop",
			shellStep("node=/opt/freeloop/bin/node", "if $node --version; then exit 0; fi",
				"mkdir -p /etc/ld.so.conf.d", "echo "+boxShared+" > /etc/ld.so.conf.d/freeloop.conf",
				"if ldconfig && $node --version; then exit 0; fi",
				`echo "FreeLoop: Node.js, which the agents need, does not run in `+image+`. Take an image that is built on Debian or Ubuntu, not on Alpine."`, "exit 1"),
		})
	}
	i.steps = append(i.steps,
		"ENV HOME="+boxHome+" LANG=${LANG:-C.UTF-8} PATH=${PATH:-/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin}:"+strings.Join(boxPath, ":"),
		// What such tools download and install is kept in the home folder, as the box may come
		// and go. Maven's wrapper takes the variable the official image sets for arguments.
		"ENV GOPATH="+boxHome+"/go CARGO_HOME="+boxHome+"/.cargo GEM_HOME="+boxHome+"/.gem BUNDLE_APP_CONFIG="+boxHome+"/.bundle npm_config_prefix="+boxHome+"/.local PIP_BREAK_SYSTEM_PACKAGES=1 MAVEN_CONFIG=",
		shellStep(fmt.Sprintf("u=%d g=%d", uid, gid),
			// Root is there already, for a Docker that runs without it (boxUser).
			`if [ $u != 0 ]; then`,
			`  sed -i -e "/^[^:]*:[^:]*:$u:/d" -e "/^agent:/d" /etc/passwd`,
			`  grep -q "^[^:]*:[^:]*:$g:" /etc/group || echo "agent:x:$g:" >> /etc/group`,
			`  echo "agent:x:$u:$g:agent:$HOME:$(command -v bash || echo /bin/sh)" >> /etc/passwd`,
			`fi`,
			`mkdir -p "$HOME" `+boxLogin+` /etc/profile.d`, `chown $u:$g "$HOME" `+boxLogin, `chmod 700 "$HOME" `+boxLogin,
			// A login shell starts from Debian's PATH, which leaves out the image's own.
			`printf 'PATH="%s"\nexport PATH\n' "$PATH" > /etc/profile.d/freeloop.sh`,
			// On Windows the project's files are another user's in here.
			`if command -v git >/dev/null; then git config --system --add safe.directory "*"; fi`),
		fmt.Sprintf("USER %d:%d", uid, gid))
	return i
}

// imageOf says what the image of the agent of npm package pkg on image is one of, each ""
// for none.
func imageOf(pkg, image string) string {
	of := "tools"
	if pkg != "" {
		of = packageName(pkg)
	}
	if image != "" {
		of += " on " + image
	}
	return of
}

// packageName is pkg without its version.
func packageName(pkg string) string {
	if at := strings.LastIndex(pkg, "@"); at > 0 {
		return pkg[:at]
	}
	return pkg
}

// BoxMade reports an image for the agent of npm package pkg on image, so that its next box
// starts in seconds: this version's, or one that most of this version's is made from.
func BoxMade(ctx context.Context, pkg, image string) bool {
	docker, err := FindDocker()
	if err != nil {
		return false
	}
	ids, _ := asksDocker(ctx, docker, "image", "ls", "-q", "--filter", "reference="+boxRepository, "--filter", "label="+boxOf+"="+imageOf(pkg, image))
	return ids != ""
}

// building has one image built once, however many sessions wait for it, and pruning keeps
// what a build stands on from being removed under it.
var (
	building sync.Map
	pruning  sync.RWMutex
)

// ensureImage builds i unless Docker has it, and returns its name. say tells the user of a
// build, which takes a while.
func (d *Docker) ensureImage(ctx context.Context, i boxImage, say func()) (string, error) {
	name := i.name()
	if d.imageID(ctx, name) != "" {
		return name, nil
	}
	lock, _ := building.LoadOrStore(name, make(chan struct{}, 1))
	select {
	case lock.(chan struct{}) <- struct{}{}:
		defer func() { <-lock.(chan struct{}) }()
	case <-ctx.Done():
		return "", ctx.Err()
	}
	if d.imageID(ctx, name) != "" {
		return name, nil
	}
	if d.opts.NoNetwork && (len(i.steps) > 1 || d.imageID(ctx, strings.TrimPrefix(i.steps[0], "FROM ")) == "") {
		return "", errors.New("an image that FreeLoop makes for this is not built yet, which takes the internet; start the session once with local-only mode off")
	}
	say()
	in, err := i.context()
	if err != nil {
		return "", err
	}
	if err := d.buildImage(ctx, i, name, in); err != nil {
		return "", err
	}
	d.pruneImages(ctx, i.of, boxKept)
	return name, nil
}

// ensureGuard returns the image for the guard of a user's container. Such a container worked
// without one, so where it cannot be had, offline for one, an older one does, or a sandbox's.
func (d *Docker) ensureGuard(ctx context.Context, base string, say func()) (string, error) {
	name, err := d.ensureImage(ctx, guardImage(base), say)
	if err == nil || ctx.Err() != nil {
		return name, err
	}
	for _, of := range []string{"guard", "base"} {
		ids, _ := asksDocker(ctx, d.docker, "image", "ls", "-q", "--filter", "reference="+boxRepository, "--filter", "label="+boxOf+"="+of)
		if newest, _, _ := strings.Cut(ids, "\n"); newest != "" {
			return newest, nil
		}
	}
	return "", err
}

// pruneImages removes the images of this that are older than kept, such as the agent's last
// version, but for those a container has, and not while others are built.
func (d *Docker) pruneImages(ctx context.Context, of, kept string) {
	if pruning.TryLock() {
		defer pruning.Unlock()
		d.run(ctx, time.Minute, nil, "image", "prune", "--all", "--force", "--filter", "label="+boxOf+"="+of, "--filter", "until="+kept)
	}
}

// buildImage builds i, whose context is in, as name. It tries again once: a download may
// fail, and a build that another app runs at the same time get in its way. What was done
// stays done.
func (d *Docker) buildImage(ctx context.Context, i boxImage, name string, in []byte) error {
	pruning.RLock()
	defer pruning.RUnlock()
	for try := 1; ; try++ {
		res, err := d.host.Exec(ctx, ExecSpec{
			Argv: d.cli("build", "--force-rm", "-t", name, "-"),
			// Without this, or when it is to be quiet, BuildKit leaves out what a step said.
			Env:   map[string]string{"BUILDKIT_PROGRESS": "plain"},
			Stdin: in, Timeout: boxBuild, Longest: boxBuild, MaxOutput: 4 << 20, // the reason comes last
		})
		switch {
		case err != nil:
			return err
		case res.ExitCode == 0 && !res.TimedOut:
			return nil
		case try == 2 || res.TimedOut || ctx.Err() != nil:
			return fmt.Errorf("the sandbox's image could not be built: %s", buildSaid(res.Output))
		}
	}
}

var (
	colours = regexp.MustCompile(`\x1b\[[0-9;]*m`)
	// ownWords is what a step of the app's says to the user, and ofSteps a builder's lines
	// about a step. BuildKit repeats those of the one that failed at the end, each after how
	// long the step had run, and lastWord is its reason.
	ownWords = regexp.MustCompile(`(?m)^(?:#\d+ )?(?:[\d.]+ )?FreeLoop: (.+)$`)
	ofSteps  = regexp.MustCompile(`^(?:\s*--->|\s*>|#\d+ |Step \d|The command '|-+$|ERROR: |\s*\d* \||Dockerfile:|Sending build context|DEPRECATED: |\s+Install the buildx|\s+https://docs\.docker\.com/go/buildx)`)
	ranFor   = regexp.MustCompile(`(?m)^\d+\.\d+ `)
	lastWord = regexp.MustCompile(`(?m)^ERROR: (?:failed to build: )?(?:failed to solve: )?(?:process ".*" )?(.+)$`)
)

// buildSaid is why a build failed, from all that it said.
func buildSaid(out string) string {
	out = colours.ReplaceAllString(out, "")
	if m := ownWords.FindStringSubmatch(out); m != nil {
		return m[1]
	}
	lines := slices.DeleteFunc(strings.Split(out, "\n"), func(l string) bool { return strings.TrimSpace(l) == "" || ofSteps.MatchString(l) })
	if m := lastWord.FindStringSubmatch(out); m != nil && len(lines) == 0 {
		return m[1]
	}
	return lastLines(ranFor.ReplaceAllString(strings.Join(lines, "\n"), ""), 4)
}

// imageID is the ID of the image that has name now, "" for none.
func (d *Docker) imageID(ctx context.Context, name string) string {
	res, err := d.host.Exec(ctx, ExecSpec{Argv: d.cli("image", "inspect", "-f", "{{.Id}}", name), Timeout: time.Minute, SeparateStderr: true})
	if err != nil || res.ExitCode != 0 {
		return ""
	}
	return strings.TrimSpace(res.Output)
}
