package environment

import (
	"archive/tar"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"time"
	"unicode"
	"unicode/utf8"
)

// The sync between the project and a working copy (ENV-008).
//
// It has no rsync in it, on purpose. Receiving from a machine that may be compromised
// would run rsync's receiver here against a hostile sender, which has a history of
// writing anywhere and reading anything (CVE-2022-29154, CVE-2024-12086). What comes
// back is a list of names and a tar stream that this file reads as data:
//   - a name it did not ask for is ignored, and only plain paths are ever asked for;
//   - only regular files are taken: no link, device or other kind is ever made here;
//   - no file gains an executable bit from over there, and an executable one here is
//     not replaced;
//   - sizes and counts are capped, with no compression to expand;
//   - a path through a symlink here is refused, and writes pass the Guard;
//   - settings that this computer runs or an agent obeys are held back, whatever they say;
//   - the user's own edits win over what comes back;
//   - if the project's ignore rules cannot be read, nothing comes back;
//   - what is replaced or deleted is set aside first, and a mass delete is not applied,
//     in one step or several.
//
// A file of the project a person runs on purpose can still change, a Makefile or a test
// among them: that is what the agent is there for, and it shows in the diff.
//
// What changed over there and is not here yet has no other copy. So a cap or a dropped
// connection puts it off and never drops it: the next pull asks for it again (behind),
// nothing removes it over there, and a start that cannot be sure that all of it came back
// keeps the whole folder (Start).
//
// A name that changed only in case can be the same file on one side. It is renamed there, and
// no file is deleted for having had another spelling (respell).

const (
	syncTimeout = 5 * time.Minute
	// Caps on what comes back in one sync, and on one file either way.
	maxSyncFile  = 64 << 20
	maxPullTotal = 1 << 30
	maxListBytes = 32 << 20
	maxListNames = 500_000
	// How many names the project's ignore rules are asked about at once. git takes its time
	// over each, and one question has a limit of its own.
	ignoreBatch = 10_000
	// What comes back over a whole session, and what is kept of what it replaces.
	maxPullSession = 16 << 30
	maxSetAside    = 1 << 30
	// What the sync remembers having told the user.
	maxSaid = 50_000
	// A delete from over there of more than this share of the files, past the count,
	// is not applied. A runaway rm or a hostile one should not empty the project.
	massDeleteCount = 25
	massDeleteShare = 4 // a quarter
)

// maxPullFiles caps the files that come back in one sync; a variable for tests.
var maxPullFiles = 20000

// synced is what the sync remembers. A file's baseline is its content when both sides
// last agreed, so a change on each side can be told apart.
type synced struct {
	baseline  map[string]string
	stats     map[string]statHash
	said      map[string]bool
	newerFlag string
	// behind is what the last pull knew of and could not bring. True is asked for again by the
	// next one. False came and was refused, as it would be again until it changes. owed is that
	// a command may have changed what no pull knows of: it has had none yet, or one that failed.
	behind map[string]bool
	owed   bool
	// listing is the ID of the last listing of what is over there (listScript).
	listing string
	// Two spellings of a name are one file where the file system ignores case (sameHere).
	// respelled has the name both sides go by for one that the list of files here may go on with,
	// as git's index does. unseen are names sent that no listing has had yet, kept when foldsThere
	// says that the other machine's file system is such a one (asSent).
	respelled  map[string]string
	unseen     map[string]bool
	foldsThere bool
	// Across the session: files deleted from here, the most files there were, what came
	// back and what was set aside.
	deleted, peakFiles   int
	pulled, setAsideSize int64
	setAsideSeq          int
}

type statHash struct {
	size int64
	mod  time.Time
	hash string
}

func newSynced() synced {
	return synced{baseline: map[string]string{}, stats: map[string]statHash{}, said: map[string]bool{}, respelled: map[string]string{}, unseen: map[string]bool{}}
}

func hashOf(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

// validSyncPath reports a relative path that means what it says on both sides: plain,
// clean, and with nothing invisible in it that could make it read as another, nor, on
// Windows, a name Windows reads as another (dosAlias).
func validSyncPath(rel string) bool {
	if rel == "" || len(rel) > 4096 || !utf8.ValidString(rel) || strings.HasPrefix(rel, "/") || strings.Contains(rel, `\`) {
		return false
	}
	for _, r := range rel {
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) {
			return false
		}
	}
	if path.Clean(rel) != rel {
		return false
	}
	for part := range strings.SplitSeq(rel, "/") {
		// A leading ~ would mean the home folder to whatever reads the path next.
		if part == "" || part == "." || part == ".." || part == "~" || len(part) > 255 {
			return false
		}
		// On Windows .git. and .git::$INDEX_ALLOCATION open .git, and GIT~1 may: the
		// names held back would be passed by another spelling. NUL or COM1 is a device.
		if dosNames && dosAlias(part) {
			return false
		}
	}
	return true
}

// What crosses is decided by name, at any depth, the way this computer's file system compares
// names, so .GIT/config is .git/config.
//
// Neither way: settings of tools and agents, which can hold secrets and which what is
// over there has no use for, and installed code. What this computer would run or an agent
// would obey with no one reading it first must not come back: a Python package in a
// .venv runs at the next python, whatever git status shows.
//
// Back only: what the other machine should have but must not change here. A project's
// AGENTS.md would steer the next local session, and a .gitignore decides what is sent:
// emptied over there, it would send every file the project ignores.
var (
	settingDirs = nameSet(".git", ".hg", ".freeloop", ".agents", ".claude", ".codex", ".gemini", ".cursor", ".opencode", ".goose", ".windsurf", ".continue", ".zed",
		".vscode", ".idea", ".direnv", ".cargo", ".bundle", ".yarn", ".mise",
		"node_modules", ".venv", "venv", "__pycache__", "site-packages")
	settingFiles = nameSet(".envrc", ".mcp.json", ".yarnrc", ".yarnrc.yml", ".pnpmfile.cjs", ".mise.toml", "mise.toml", ".rtx.toml", ".tool-versions", "opencode.json", ".nvim.lua", ".nvimrc", ".exrc")
	// mise's other files: by environment (mise.local.toml, .mise.production.toml) and in
	// folders (mise/config.toml, .config/mise/conf.d/*.toml).
	settingPatterns = []string{"mise.*.toml", ".mise.*.toml", "mise/config.toml", "mise/config.*.toml", ".config/mise", ".config/mise.*.toml"}
	heldDirs        = nameSet(".devcontainer", ".husky", ".githooks", ".lefthook", ".github", ".gitlab", ".circleci", ".mvn")
	heldFiles       = nameSet(append([]string{"agents.md", "agents.override.md", "claude.md", "claude.local.md", "gemini.md", ".goosehints",
		".gitignore", ".ignore", ".gitattributes", ".gitmodules", ".lfsconfig",
		// With objects and refs beside it, a HEAD makes its folder a bare repository, and
		// git run there obeys the config beside it, whose core.fsmonitor is a command.
		"head",
		".devcontainer.json", ".pre-commit-config.yaml", ".gitlab-ci.yml", ".travis.yml", ".bazelrc", "gradle.properties", ".pylintrc", "pylintrc",
		".huskyrc", ".lintstagedrc"}, LefthookFiles()...)...)
	// Hook runners' configs by their name's start, whatever format they are in.
	heldPatterns = []string{".huskyrc.*", "husky.config.*", ".lintstagedrc.*", "lint-staged.config.*"}
	secretDirs   = nameSet(".ssh", ".gnupg", ".aws", ".azure", ".gcloud", ".kube", ".docker", ".terraform")
	// Whole names, and how a name starts or ends.
	secretFiles = nameSet(".netrc", ".npmrc", ".pypirc", ".git-credentials", ".pgpass", ".vault-token", ".s3cfg", ".htpasswd", "kubeconfig", "terraform.tfvars")
)

func nameSet(names ...string) map[string]bool {
	set := make(map[string]bool, len(names))
	for _, n := range names {
		set[FoldPath(n)] = true
	}
	return set
}

// inAny reports a path that is one of the names or inside one.
func inAny(parts []string, dirs, files map[string]bool) bool {
	for _, part := range parts[:len(parts)-1] {
		if dirs[part] {
			return true
		}
	}
	last := parts[len(parts)-1]
	return dirs[last] || files[last]
}

// LefthookFiles are lefthook's config files: lefthook.yml and its other formats, with or
// without a leading dot, and the -local ones beside them.
func LefthookFiles() []string {
	var out []string
	for _, dot := range []string{"", "."} {
		for _, name := range []string{"lefthook", "lefthook-local"} {
			for _, ext := range []string{".yml", ".yaml", ".toml", ".json", ".jsonc"} {
				out = append(out, dot+name+ext)
			}
		}
	}
	return out
}

// PartsMatch reports a path, given as its folded names, that is or is inside what a
// pattern names, at any depth. A pattern is names separated by slashes, each a
// path.Match glob: ".hg", ".huskyrc.*", "mise/config.toml".
func PartsMatch(parts, patterns []string) bool {
	for _, pattern := range patterns {
		want := strings.Split(FoldPath(pattern), "/")
		for i := 0; i+len(want) <= len(parts); i++ {
			if slices.EqualFunc(want, parts[i:i+len(want)], func(w, p string) bool {
				ok, _ := path.Match(w, p)
				return ok
			}) {
				return true
			}
		}
	}
	return false
}

// settingPath reports a path that crosses neither way. A pattern of acted is one the
// permission policy knows something outside a session acts on.
func settingPath(rel string, acted []string) bool {
	parts := strings.Split(FoldPath(rel), "/")
	return inAny(parts, settingDirs, settingFiles) || PartsMatch(parts, settingPatterns) || PartsMatch(parts, acted)
}

// heldPath reports a path that does not come back.
func heldPath(rel string) bool {
	parts := strings.Split(FoldPath(rel), "/")
	return inAny(parts, settingDirs, settingFiles) || PartsMatch(parts, settingPatterns) ||
		inAny(parts, heldDirs, heldFiles) || PartsMatch(parts, heldPatterns)
}

// SyncHeldNames lists the names of files and folders, and the patterns, the sync keeps
// from crossing, one way or both, for the permission policy to be checked against
// (SEC-005).
func SyncHeldNames() []string {
	var out []string
	for _, set := range []map[string]bool{settingDirs, settingFiles, heldDirs, heldFiles} {
		for name := range set {
			out = append(out, name)
		}
	}
	out = append(append(out, settingPatterns...), heldPatterns...)
	slices.Sort(out)
	return out
}

// SecretPath reports a path, relative to the project, that holds secrets by its name:
// what the sync never sends or brings back, tracked or not, and the broker asks about
// before it is read.
func SecretPath(rel string) bool {
	parts := strings.Split(FoldPath(rel), "/")
	if inAny(parts, secretDirs, secretFiles) {
		return true
	}
	name := parts[len(parts)-1]
	switch name {
	case ".env.example", ".env.sample", ".env.template":
		return false
	}
	for _, p := range []string{".env.", "id_rsa", "id_dsa", "id_ecdsa", "id_ed25519", "credentials", "secret", "service-account", "service_account", "serviceaccount"} {
		if strings.HasPrefix(name, p) {
			return true
		}
	}
	if name == ".env" {
		return true
	}
	for _, ext := range []string{".env", ".pem", ".key", ".p12", ".pfx", ".ppk", ".keystore", ".jks", ".tfvars", ".tfvars.json", ".tfstate", ".tfstate.backup", "-key.json", "_key.json"} {
		if strings.HasSuffix(name, ext) {
			return true
		}
	}
	return false
}

// askDenied takes up what the deny rules cover now: once for all the paths a copy is about
// to decide on.
func (s *SSH) askDenied() {
	if s.opts.Denied != nil {
		s.noRead, s.noWrite = s.opts.Denied()
	}
}

// keepsHere reports a path that is not sent, and the reason to tell the user.
func (s *SSH) keepsHere(rel string) (bool, string) {
	switch {
	case !validSyncPath(rel):
		return true, "its name is unusual"
	case SecretPath(rel):
		return true, "it looks like a secret"
	case s.noRead != nil && s.noRead(rel):
		return true, "a deny rule covers it"
	case settingPath(rel, s.acted):
		return true, "it is a tool's settings or installed code"
	}
	return false, ""
}

// localHash is the hash of a file here, by way of its size and time when those have
// not changed; "" when it is not a regular file reachable without a symlink.
func (s *SSH) localHash(rel string) string {
	abs := filepath.Join(s.host.Root(), filepath.FromSlash(rel))
	if symlinkOnPath(abs, []string{s.host.Root()}) != "" {
		return ""
	}
	fi, err := os.Lstat(abs)
	if err != nil || !fi.Mode().IsRegular() {
		return ""
	}
	if c, ok := s.stats[rel]; ok && c.size == fi.Size() && c.mod.Equal(fi.ModTime()) {
		return c.hash
	}
	// By its absolute path, which nothing reads as anything else.
	b, err := s.readHere(abs)
	if err != nil {
		return ""
	}
	h := hashOf(b)
	s.stats[rel] = statHash{size: fi.Size(), mod: fi.ModTime(), hash: h}
	return h
}

// readHere reads a file of the project, up to the sync's own limit. ReadFile's is lower, and
// what is between the two came back once and could then not be read: the next push took it for
// deleted and removed it over there.
func (s *SSH) readHere(abs string) ([]byte, error) {
	file, err := s.host.fs.open(abs)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	if fi, err := file.Stat(); err != nil {
		return nil, err
	} else if !fi.Mode().IsRegular() {
		return nil, errors.New("not a regular file")
	}
	b, err := io.ReadAll(io.LimitReader(file, maxSyncFile+1))
	if err == nil && len(b) > maxSyncFile {
		return nil, fmt.Errorf("more than %d MB", maxSyncFile>>20)
	}
	return b, err
}

// push sends what changed here since the two sides last agreed, and removes there what
// went from here. Secrets and what a deny rule covers stay here. The tar is written
// here, of regular files only, so nothing of this computer is reachable through a link.
func (s *SSH) push(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, syncTimeout)
	defer cancel()
	list, err := s.opts.ListFiles(ctx)
	if err != nil {
		return err
	}
	s.askDenied()
	type sending struct {
		rel, hash string
		exec      bool
	}
	var send []sending
	present := map[string]bool{}
	var kept, links, large, both, blind []string
	for _, name := range list {
		rel := s.nameThere(name)
		if present[rel] {
			continue // listed in two spellings
		}
		if skip, why := s.keepsHere(rel); skip {
			kept = append(kept, rel+" ("+why+")")
			continue
		}
		abs := filepath.Join(s.host.Root(), filepath.FromSlash(rel))
		if symlinkOnPath(abs, []string{s.host.Root()}) != "" {
			links = append(links, rel)
			continue
		}
		fi, err := os.Lstat(abs)
		if err != nil {
			continue
		}
		if !fi.Mode().IsRegular() {
			continue
		}
		if fi.Size() > maxSyncFile {
			large = append(large, rel)
			continue
		}
		h := s.localHash(rel)
		if h == "" {
			continue
		}
		present[rel] = true
		if h != s.baseline[rel] {
			send = append(send, sending{rel: rel, hash: h, exec: fi.Mode().Perm()&0o111 != 0})
			if _, waits := s.behind[rel]; waits {
				both = append(both, rel)
			} else if s.owed {
				// The pull before this failed, so nobody knows whether it changed there too.
				blind = append(blind, rel)
			}
		}
	}
	s.tell("kept", kept, "Not copied to %s: %s.")
	s.tell("links", links, "Symbolic links are not copied to %s: %s.")
	s.tell("large", large, "Too large to copy to %s: %s.")
	s.tell("both", both, "Changed both here and on %s; the version here stays and replaces the other: %s.")
	s.tell("blind", blind, "Copied to %s, although what commands changed there could not be brought back before. If they changed one of these too, that change is gone: %s.")

	var gone []string
	for rel := range s.baseline {
		// What changed over there and is not here yet stays there, though the older version
		// went from here: a pull brings it. One that failed may not know of it, so until the
		// next is through nothing is removed.
		if _, waits := s.behind[rel]; !present[rel] && !waits && !s.owed {
			gone = append(gone, rel)
		}
	}
	if len(send) > 0 {
		var buf bytes.Buffer
		tw := tar.NewWriter(&buf)
		written := 0
		flush := func() error {
			if written == 0 {
				return nil
			}
			if err := tw.Close(); err != nil {
				return err
			}
			if err := s.script(ctx, syncTimeout, buf.Bytes(), `cd "$1" && exec tar -xof -`, s.work); err != nil {
				return err
			}
			buf.Reset()
			tw = tar.NewWriter(&buf)
			written = 0
			return nil
		}
		for _, f := range send {
			b, err := s.readHere(filepath.Join(s.host.Root(), filepath.FromSlash(f.rel)))
			if err != nil {
				return fmt.Errorf("read %s: %w", f.rel, err)
			}
			mode := int64(0o644)
			if f.exec {
				mode = 0o755
			}
			if err := tw.WriteHeader(&tar.Header{Typeflag: tar.TypeReg, Name: "./" + f.rel, Mode: mode, Size: int64(len(b)), ModTime: time.Now()}); err != nil {
				return err
			}
			if _, err := tw.Write(b); err != nil {
				return err
			}
			written++
			if buf.Len() > 64<<20 {
				if err := flush(); err != nil {
					return err
				}
			}
		}
		if err := flush(); err != nil {
			return err
		}
		for _, f := range send {
			if _, known := s.baseline[f.rel]; !known && s.foldsThere {
				s.unseen[f.rel] = true
			}
			s.baseline[f.rel] = f.hash
			delete(s.behind, f.rel)
			delete(s.said, "held:"+f.rel)
		}
	}
	if len(gone) > 0 {
		remove := gone
		if s.foldsThere {
			// A name that is still here in another spelling is the same file over there: the one
			// just sent, when it was renamed here.
			here := make(map[string]bool, len(present))
			for rel := range present {
				here[FoldPath(rel)] = true
			}
			remove = slices.DeleteFunc(slices.Clone(gone), func(rel string) bool { return here[FoldPath(rel)] })
		}
		if len(remove) > 0 {
			if err := s.removeThere(ctx, remove); err != nil {
				return err
			}
		}
		for _, rel := range gone {
			delete(s.baseline, rel)
			delete(s.stats, rel)
		}
	}
	return nil
}

// removeThere deletes files of the working copy, named on standard input so that no
// name is read by a shell.
func (s *SSH) removeThere(ctx context.Context, rels []string) error {
	var names bytes.Buffer
	for _, rel := range rels {
		names.WriteString("./" + rel + "\x00")
	}
	return s.script(ctx, syncTimeout, names.Bytes(), `cd "$1" && exec xargs -0 rm -f --`, s.work)
}

// tell says something about a set of paths once, and again only when the set grows.
func (s *SSH) tell(key string, paths []string, format string) {
	if len(paths) == 0 {
		return
	}
	if len(s.said) > maxSaid {
		clear(s.said)
	}
	said := strings.Join(paths, "\x00")
	if s.said[key+":"+said] {
		return
	}
	s.said[key+":"+said] = true
	if s.opts.Notify != nil {
		s.opts.Notify(fmt.Sprintf(format, s.opts.Host, listed(paths)))
	}
}

// listed names paths, not all of a long list.
func listed(paths []string) string {
	const shown = 12
	sorted := slices.Sorted(slices.Values(paths))
	if len(sorted) > shown {
		return fmt.Sprintf("%s and %d more", strings.Join(sorted[:shown], ", "), len(sorted)-shown)
	}
	return strings.Join(sorted, ", ")
}

// The state folder over there says how far the two sides have come, for the next pull and for
// the next start, which has nothing else to go by:
//   - m0: what had changed by this time has come back, or is known here to be behind;
//   - back: all that had changed by this time has come back. A command that may write removes
//     it first, so it is missing when one had no pull, or one that was not complete. With a
//     word in it, nothing but a start has put files there since.
//
// Both are the time a listing began. listScript notes it as m0-<id> and back-<id>, the ID being
// that listing's, and settleScript gives the two their names when its pull is through. So a
// pull that fails has the next one list the same again.

// remoteLists are the names over there: every regular file, those changed since a marker,
// what is neither a file nor a folder, the files too large to bring, and the folders of
// installed code. They are data. Each is split at NUL.
type remoteLists struct {
	all, changed, other, large, installed []string
}

// listScript prints the lists, each with an empty name after it. It never descends into the
// working copy's own .git, nor into folders of installed code: nothing in those crosses
// (settingDirs), and after an install they alone can hold more files than are looked at. A
// marker that is not there has every file count as changed.
const listScript = `cd "$1" || exit 3
rm -f "$2"/m0-* "$2"/back-*
true > "$2/m0-$6"
true > "$2/back-$6"
code='( -name node_modules -o -name .venv -o -name venv -o -name __pycache__ -o -name site-packages )'
list() { find . -name .git -prune -o -type d $code -prune -o "$@"; }
list -type f -print0
printf '\000'
if [ -e "$2/$4" ]; then list -type f "$3" "$2/$4" -print0; else list -type f -print0; fi
printf '\000'
list ! -type f ! -type d -print0
printf '\000'
list -type f -size "+$5" -print0
printf '\000'
find . -name .git -prune -o -type d $code -prune -print0
printf '\000'`

// settleScript records that the pull with listing $2 is through: what was on it is here or
// known to be behind, and with $3 all of it is here. When it arrives late, with another
// command begun or another listing made, what it would put in place is gone.
const settleScript = `cd "$1" || exit 3
if [ -e "m0-$2" ]; then mv -f "m0-$2" m0; fi
if [ -n "$3" ] && [ -e "back-$2" ]; then mv -f "back-$2" back; fi`

func parseLists(out []byte) (remoteLists, error) {
	if len(out) > maxListBytes {
		return remoteLists{}, errors.New("the other machine listed more than can be right")
	}
	var lists remoteLists
	sections := []*[]string{&lists.all, &lists.changed, &lists.other, &lists.large, &lists.installed}
	section := 0
	names := strings.Split(string(out), "\x00")
	if len(names) > maxListNames {
		return remoteLists{}, fmt.Errorf("the other machine listed %d files, more than the %d that are looked at", len(names), maxListNames)
	}
	for _, name := range names {
		if name == "" {
			section++
			continue
		}
		if section < len(sections) {
			*sections[section] = append(*sections[section], strings.TrimPrefix(name, "./"))
		}
	}
	// The empty name after each list, and the one after the last NUL.
	if section <= len(sections) {
		return remoteLists{}, errors.New("the other machine's list of files was cut short")
	}
	return lists, nil
}

// remoteFiles asks for the lists, with what changed since a marker of the state folder.
func (s *SSH) remoteFiles(ctx context.Context, marker string) (remoteLists, error) {
	s.listing = newExecID()
	// find counts a file's size in blocks of 512 bytes, rounded up.
	out, err := s.readRemote(ctx, maxListBytes, listScript, s.work, s.state, s.newerFlag, marker, fmt.Sprint(maxSyncFile/512), s.listing)
	if err != nil {
		return remoteLists{}, err
	}
	lists, err := parseLists(out)
	if err == nil && s.foldsThere {
		s.asSent(&lists)
	}
	return lists, err
}

// readRemote runs a script and returns its standard output, up to limit.
func (s *SSH) readRemote(ctx context.Context, limit int64, script string, args ...string) ([]byte, error) {
	var out bytes.Buffer
	err := s.streamRemote(ctx, nil, func(r io.Reader) error {
		_, err := io.Copy(&out, io.LimitReader(r, limit+1))
		return err
	}, script, args...)
	if err != nil {
		return nil, err
	}
	if int64(out.Len()) > limit {
		return nil, errors.New("the other machine sent more than can be right")
	}
	return out.Bytes(), nil
}

// errFlooded is a machine that goes on sending past the end of what it was asked for.
var errFlooded = errors.New("the other machine kept sending after it was done")

// streamRemote runs a script and gives its standard output to read. It has its own
// process and not Spawn's, whose pipe closes when the process exits, with the end of a
// fast stream unread. A reader that stops early ends the process, and past the end of
// what it was to send a machine gets little more of a hearing, so one that keeps
// sending cannot hold this up.
func (s *SSH) streamRemote(ctx context.Context, stdin []byte, read func(io.Reader) error, script string, args ...string) error {
	argv := s.sshArgv(script, args...)
	cmd := exec.Command(argv[0], argv[1:]...)
	cmd.Dir = "/"
	cmd.Env = baseEnv()
	cmd.Stdin = bytes.NewReader(stdin)
	pr, pw := io.Pipe()
	errOut := &capped{limit: 64 << 10}
	cmd.Stdout, cmd.Stderr = pw, errOut
	setProcessGroup(cmd)
	cmd.WaitDelay = waitDelay
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("environment: start %s: %w", cmd.Path, err)
	}
	if err := joinGroup(cmd); err != nil {
		killProcessGroup(cmd)
		cmd.Wait()
		return fmt.Errorf("environment: start %s: %w", cmd.Path, err)
	}
	readDone := make(chan error, 1)
	var flooded atomic.Bool
	go func() {
		err := read(pr)
		if err == nil {
			if n, _ := io.Copy(io.Discard, io.LimitReader(pr, 1<<20)); n >= 1<<20 {
				flooded.Store(true)
				killProcessGroup(cmd)
			}
		} else {
			killProcessGroup(cmd)
		}
		// A write after this fails, which ends the copy into pw.
		pr.CloseWithError(errors.New("no longer reading"))
		readDone <- err
	}()
	started := track(cmd.Process.Pid, cmd.Path)
	waited := make(chan error, 1)
	go func() {
		err := cmd.Wait()
		stopGroup(cmd.Process.Pid)
		untrack(cmd.Process.Pid, started)
		waited <- err
	}()
	var waitErr error
	select {
	case waitErr = <-waited:
	case <-ctx.Done():
		killProcessGroup(cmd)
		waitErr = <-waited
	}
	pw.Close()
	readErr := <-readDone
	switch {
	case readErr != nil:
		return readErr
	case flooded.Load():
		return errFlooded
	case ctx.Err() != nil:
		return errors.New("no answer in time")
	case waitErr != nil:
		said := strings.TrimSpace(errOut.String())
		if said == "" {
			said = waitErr.Error()
		}
		return s.connectError(ExecResult{Stderr: said})
	}
	return nil
}

// pull brings back what changed over there. It returns what the user and the agent
// should know. A file that does not come back keeps its baseline, so the next push does
// not take it for a change here, and the next pull asks for it again.
func (s *SSH) pull(ctx context.Context) ([]string, error) {
	ctx, cancel := context.WithTimeout(ctx, syncTimeout)
	defer cancel()
	lists, err := s.remoteFiles(ctx, "m0")
	if err != nil {
		return nil, err
	}
	everything := map[string]bool{}
	var odd []string
	wanted := map[string]bool{}
	consider := func(rel string) {
		if !validSyncPath(rel) {
			odd = append(odd, fmt.Sprintf("%q", rel))
			return
		}
		wanted[rel] = true
	}
	for _, rel := range lists.all {
		everything[rel] = true
		// New, or a name that moved here with its old time, or to be asked for again.
		_, known := s.baseline[rel]
		if again, waits := s.behind[rel]; again || !known && !waits {
			consider(rel)
		}
	}
	for _, rel := range lists.changed {
		if everything[rel] {
			consider(rel)
		}
	}
	// One name stands for all that is in a folder of installed code: the project ignores it,
	// or it is held back below and told like any other.
	for _, dir := range lists.installed {
		consider(dir + "/*")
	}
	var notes []string
	throughLink, submodule, err := s.sift(ctx, wanted)
	if fresh := s.fresh("link", throughLink); len(fresh) > 0 {
		notes = append(notes, fmt.Sprintf("Not brought back from %s, because a symbolic link here is on the way: %s.", s.opts.Host, listed(fresh)))
	}
	if fresh := s.fresh("submodule", submodule); len(fresh) > 0 {
		notes = append(notes, fmt.Sprintf("Not brought back from %s, because they are in a git submodule, whose files are not copied there either: %s.", s.opts.Host, listed(fresh)))
	}
	if err != nil {
		return notes, err
	}
	var held []string
	s.askDenied()
	for rel := range wanted {
		if s.holdBack(rel) || s.bareRepoConfig(rel, lists.all) {
			held = append(held, rel)
			delete(wanted, rel)
		}
	}
	s.respell(wanted, everything)
	// What stays over there this time, which is behind afterwards. The caps come only here, for
	// what the project's rules let come back.
	left := map[string]bool{}
	for rel, again := range s.behind {
		if !again && everything[rel] && !wanted[rel] {
			left[rel] = false
		}
	}
	var large []string
	for _, rel := range lists.large {
		if wanted[rel] {
			large = append(large, rel)
			left[rel] = true
			delete(wanted, rel)
		}
	}
	notes = append(notes, s.syncNotes(nil, large, nil, 0)...)
	// The project's own files go first, since what is new can be a build's output.
	var ask, added []string
	for _, rel := range slices.Sorted(maps.Keys(wanted)) {
		if _, known := s.baseline[rel]; known {
			ask = append(ask, rel)
		} else {
			added = append(added, rel)
		}
	}
	ask = append(ask, added...)
	var missing []string
	var why error
	if len(ask) > maxPullFiles {
		why = fmt.Errorf("no more than %d files come back at once", maxPullFiles)
		missing = slices.Clone(ask[maxPullFiles:])
		ask = ask[:maxPullFiles]
	}
	if len(ask) > 0 {
		asked := make(map[string]bool, len(ask))
		var names bytes.Buffer
		for _, rel := range ask {
			asked[rel] = true
			names.WriteString("./" + rel + "\x00")
		}
		err := s.streamRemote(ctx, names.Bytes(), func(r io.Reader) error {
			more, err := s.applyTar(r, asked)
			notes = append(notes, more...)
			return err
		}, `cd "$1" && COPYFILE_DISABLE=1 exec tar --null -T - -cf -`, s.work)
		if err != nil {
			why = err
		}
		for _, rel := range ask {
			if waiting, unsettled := asked[rel]; waiting {
				missing = append(missing, rel)
			} else if unsettled {
				// It came, and applyTar said why it is not here. One both sides have that runs here
				// would be refused again, and again cost its transfer.
				_, known := s.baseline[rel]
				left[rel] = !known || !s.runsHere(rel)
			}
		}
	}
	for _, rel := range missing {
		left[rel] = true
	}
	s.behind = left
	switch {
	case errors.Is(why, errFlooded):
		return notes, why
	case len(missing) > 0:
		if why == nil {
			why = errors.New("they were not sent")
		}
		// Once for the same files and the same reason: each command would say it again.
		notes = append(notes, s.fresh("missing", []string{fmt.Sprintf("Not everything that changed on %s is here yet (%v). Still there: %s. The next command goes on with it.", s.opts.Host, why, listed(missing))})...)
	default:
		// Only now: what is gone over there may have another name, which has to be here first.
		// An error says nothing when all that was asked for came: tar fails for a file that
		// changed as it read, and the next listing has that one again.
		notes = append(notes, s.applyDeletes(everything)...)
	}
	if fresh := s.fresh("held", held); len(fresh) > 0 {
		notes = append(notes, fmt.Sprintf("Held back on %s and not applied to the project here: %s. These are settings this computer or an agent would act on, secrets, or paths a deny rule covers; copy them by hand if you want them.", s.opts.Host, listed(fresh)))
	}
	if fresh := s.fresh("odd", odd); len(fresh) > 0 {
		notes = append(notes, fmt.Sprintf("Not brought back from %s, because of their names: %s.", s.opts.Host, listed(fresh)))
	}
	var others []string
	for _, rel := range lists.other {
		others = append(others, fmt.Sprintf("%q", rel))
	}
	if fresh := s.fresh("other", others); len(fresh) > 0 {
		notes = append(notes, fmt.Sprintf("Only regular files come back, so these stay on %s: %s.", s.opts.Host, listed(fresh)))
	}
	s.owed = false
	s.settle(ctx, len(left) == 0)
	return notes, nil
}

// settle records over there how far the pull has come, in a time of its own: one that was cut
// for taking too long has come some way too. Failing loses nothing. What changed is listed
// once more, and a start keeps the copy.
func (s *SSH) settle(ctx context.Context, all bool) {
	said := ""
	if all {
		said = "all"
	}
	s.script(context.WithoutCancel(ctx), 10*time.Second, nil, settleScript, s.state, s.listing, said)
}

// sift takes out of rels what the project's ignore rules keep over there, and what it returns:
// what a symbolic link here is on the way of, which is not written, and what is in a submodule.
// Git refuses to judge either, for all the others too. Rules that cannot be read bring nothing
// back: what they would have kept out could be a package that runs here. The list decides
// nothing about what is ignored by itself.
func (s *SSH) sift(ctx context.Context, rels map[string]bool) (throughLink, submodule []string, err error) {
	root := s.host.Root()
	linked := map[string]bool{root: false} // by folder, as one can hold very many of them
	for rel := range rels {
		abs := filepath.Join(root, filepath.FromSlash(rel))
		dir := filepath.Dir(abs)
		if _, looked := linked[dir]; !looked {
			linked[dir] = symlinkOnPath(dir, []string{root}) != ""
		}
		if fi, err := os.Lstat(abs); linked[dir] || err == nil && fi.Mode()&os.ModeSymlink != 0 {
			throughLink = append(throughLink, rel)
			delete(rels, rel)
		}
	}
	if s.opts.Ignored == nil {
		return throughLink, nil, nil
	}
	for batch := range slices.Chunk(slices.Collect(maps.Keys(rels)), ignoreBatch) {
		ignored, inside, err := s.opts.Ignored(ctx, batch)
		if err != nil {
			return throughLink, submodule, fmt.Errorf("read the project's ignore rules: %w", err)
		}
		submodule = append(submodule, inside...)
		for _, rel := range slices.Concat(ignored, inside) {
			delete(rels, rel)
		}
	}
	return throughLink, submodule, nil
}

// allBack reports that nothing has changed over there since all of it had come back. A
// process that a command left running can have gone on, and what it wrote is work as well.
// When that cannot be told the answer is no.
func (s *SSH) allBack(ctx context.Context) bool {
	lists, err := s.remoteFiles(ctx, "back")
	if err != nil {
		return false
	}
	s.askDenied()
	since := map[string]bool{}
	for _, rel := range lists.changed {
		if validSyncPath(rel) && !s.holdBack(rel) {
			since[rel] = true
		}
	}
	_, _, err = s.sift(ctx, since)
	return err == nil && len(since) == 0
}

// Two spellings of a name that differ in case, or in how an accent is written, are one file to
// some file systems, as a rule on macOS and Windows, and two to others. A file renamed in that
// alone is a new name and a deleted one in the lists, and the same file on the side that ignores
// it, where deleting the old name would delete the file. What follows goes by the file itself
// here, and by what prepareScript found over there.

// sameHere reports two names that are one file of the project here.
func (s *SSH) sameHere(a, b string) bool {
	root := s.host.Root()
	var files [2]os.FileInfo
	for i, rel := range []string{a, b} {
		abs := filepath.Join(root, filepath.FromSlash(rel))
		fi, err := os.Lstat(abs)
		if err != nil || !fi.Mode().IsRegular() || symlinkOnPath(abs, []string{root}) != "" {
			return false
		}
		files[i] = fi
	}
	return os.SameFile(files[0], files[1])
}

// respell gives files here the spelling their names have over there now: a new name there that is
// here the file of one both sides had, which is gone there. Only names change, so what else
// changed in such a file comes back like any other change, and the user's edits stay. What is held
// back goes by the new name and keeps its own here. What cannot be renamed keeps its name too, and
// applyTar says so.
func (s *SSH) respell(wanted, everything map[string]bool) {
	gone := map[string]string{}
	for rel := range s.baseline {
		if !everything[rel] {
			gone[FoldPath(rel)] = rel
		}
	}
	if len(gone) == 0 {
		return
	}
	for _, rel := range slices.Sorted(maps.Keys(everything)) {
		fold := FoldPath(rel)
		old, ok := gone[fold]
		if _, known := s.baseline[rel]; known || !ok || !validSyncPath(rel) || !s.sameHere(old, rel) {
			continue
		}
		if wanted[rel] {
			if s.holdBack(old) || s.renameHere(old, rel) != nil {
				continue
			}
		} else if !s.holdBack(rel) {
			continue
		}
		delete(gone, fold)
		s.baseline[rel] = s.baseline[old]
		s.goesBy(old, rel)
	}
}

// renameHere gives a file of the project another spelling of its name, and the folders it is in,
// the outermost first: what is below one is found under either spelling.
func (s *SSH) renameHere(old, name string) error {
	from, to := strings.Split(old, "/"), strings.Split(name, "/")
	if len(from) != len(to) {
		return errors.New("not another spelling of the name")
	}
	dir := s.host.Root()
	for i := range to {
		was, now := filepath.Join(dir, from[i]), filepath.Join(dir, to[i])
		if was != now {
			for _, p := range []string{was, now} {
				if err := s.opts.Guard.CheckWrite(p); err != nil {
					return err
				}
			}
			if err := os.Rename(was, now); err != nil {
				return err
			}
		}
		dir = now
	}
	return nil
}

// goesBy records that what both sides had as old they have as name.
func (s *SSH) goesBy(old, name string) {
	delete(s.baseline, old)
	delete(s.stats, old)
	s.respelled[old] = name
	delete(s.respelled, name)
}

// nameThere is the name both sides go by for rel, which is as the list of files here has it.
func (s *SSH) nameThere(rel string) string {
	name := rel
	for {
		if _, known := s.baseline[name]; known {
			return name
		}
		// It ends: the name goesBy leads to leads nowhere itself.
		next, ok := s.respelled[name]
		if !ok {
			return rel
		}
		name = next
	}
}

// asSent puts the names that were sent into the lists of a machine that ignores case, where it
// has another spelling of them: a folder there keeps its name, so what is sent into comp/ may be
// in Comp/. Otherwise that would be a file made there, and the one sent a deleted one. Once a
// name was listed as it was sent, another spelling of it is a rename over there.
func (s *SSH) asSent(lists *remoteLists) {
	for _, rel := range lists.all {
		delete(s.unseen, rel)
	}
	sent := map[string]string{}
	for rel := range s.unseen {
		if _, known := s.baseline[rel]; known {
			sent[FoldPath(rel)] = rel
		} else {
			delete(s.unseen, rel)
		}
	}
	if len(sent) == 0 {
		return
	}
	for _, list := range [][]string{lists.all, lists.changed, lists.large} {
		for i, rel := range list {
			if _, known := s.baseline[rel]; known {
				continue
			}
			if name, ok := sent[FoldPath(rel)]; ok {
				list[i] = name
			}
		}
	}
}

// notRespelled leaves out of the names gone from over there those that are still there in another
// spelling. Where the two are one file here, deleting the one would delete the other. Where they
// are two files here and one over there, the one not listed there was never deleted.
func (s *SSH) notRespelled(gone []string, remote map[string]bool) []string {
	if len(gone) == 0 {
		return nil
	}
	there := make(map[string]string, len(remote))
	for rel := range remote {
		there[FoldPath(rel)] = rel
	}
	return slices.DeleteFunc(gone, func(rel string) bool {
		name, ok := there[FoldPath(rel)]
		if !ok || !s.unseen[rel] && !s.sameHere(rel, name) {
			return false
		}
		if _, known := s.baseline[name]; known && !s.unseen[rel] {
			s.goesBy(rel, name)
		}
		return true
	})
}

// fresh returns those of paths not yet told to the user.
func (s *SSH) fresh(kind string, paths []string) []string {
	if len(s.said) > maxSaid {
		clear(s.said)
	}
	var out []string
	for _, p := range paths {
		if !s.said[kind+":"+p] {
			s.said[kind+":"+p] = true
			out = append(out, p)
		}
	}
	return out
}

// bareRepoConfig reports a file named config beside a HEAD, here or over there, which
// together with objects and refs is a repository git would obey. A project can track a
// HEAD of its own, so holding HEAD back is not enough.
func (s *SSH) bareRepoConfig(rel string, remote []string) bool {
	if FoldPath(path.Base(rel)) != "config" {
		return false
	}
	dir := path.Dir(rel)
	if _, err := os.Lstat(filepath.Join(s.host.Root(), filepath.FromSlash(dir), "HEAD")); err == nil {
		return true
	}
	want := FoldPath(path.Join(dir, "HEAD"))
	return slices.ContainsFunc(remote, func(r string) bool { return FoldPath(r) == want })
}

// holdBack reports a path that must not change here from over there.
func (s *SSH) holdBack(rel string) bool {
	return heldPath(rel) || settingPath(rel, s.acted) || SecretPath(rel) ||
		s.noWrite != nil && s.noWrite(rel) || s.noRead != nil && s.noRead(rel)
}

// runsHere reports a name that is executable here, or a folder, which nothing from over
// there replaces.
func (s *SSH) runsHere(rel string) bool {
	fi, err := os.Lstat(filepath.Join(s.host.Root(), filepath.FromSlash(rel)))
	return err == nil && fi.Mode().Perm()&0o111 != 0
}

// applyTar reads a tar stream as data and applies the regular files in it that were
// asked for, each at most once. Everything else in the stream is skipped and counted:
// a sender with a different idea of what to send is itself worth telling. What is settled
// leaves wanted: it is here now, or the version here replaces it. Of the rest, true is what
// did not come, and false what came and cannot be here.
func (s *SSH) applyTar(r io.Reader, wanted map[string]bool) ([]string, error) {
	var (
		strange          int
		total            int64
		conflicts, large []string
		failed           []string
		seen             int
	)
	stop := func(err error) ([]string, error) {
		return s.syncNotes(conflicts, large, failed, strange), err
	}
	// The names both sides have by how a file system that ignores case reads them, made when a
	// new name turns out to be here already.
	var folded map[string]string
	agreed := func(rel, hash string) {
		s.baseline[rel] = hash
		if folded != nil {
			folded[FoldPath(rel)] = rel
		}
		delete(wanted, rel)
	}
	// Entries it skips cost time too, so the whole stream has a limit.
	tr := tar.NewReader(io.LimitReader(r, maxPullTotal+int64(maxPullFiles)*4096))
	for {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return stop(fmt.Errorf("read what came back: %w", err))
		}
		if seen++; seen > maxPullFiles+1000 {
			return stop(errors.New("the other machine sent more entries than were asked for"))
		}
		rel := strings.TrimPrefix(h.Name, "./")
		if h.Typeflag != tar.TypeReg || !wanted[rel] {
			// A directory entry is harmless; anything else was not asked for.
			if h.Typeflag != tar.TypeDir {
				strange++
			}
			continue
		}
		if h.Size < 0 || h.Size > maxSyncFile {
			wanted[rel] = false
			large = append(large, rel)
			continue
		}
		if total += h.Size; total > maxPullTotal {
			return stop(fmt.Errorf("more than %d MB changed at once", maxPullTotal>>20))
		}
		if s.pulled += h.Size; s.pulled > maxPullSession {
			return stop(fmt.Errorf("more than %d GB has come back in this session, which is more than can be right", maxPullSession>>30))
		}
		b, err := io.ReadAll(io.LimitReader(tr, maxSyncFile+1))
		if err != nil {
			return stop(fmt.Errorf("read %s: %w", rel, err))
		}
		if int64(len(b)) != h.Size {
			strange++
			continue
		}
		wanted[rel] = false // once only
		hash := hashOf(b)
		base, known := s.baseline[rel]
		if known && hash == base {
			delete(wanted, rel)
			continue
		}
		here := s.localHash(rel)
		abs := filepath.Join(s.host.Root(), filepath.FromSlash(rel))
		exists := false
		if _, err := os.Lstat(abs); err == nil {
			exists = true
		}
		// Two files over there that are one here: the second cannot come, and is asked for again in
		// case the first goes. Counted as here it would be deleted there by the next push, as the
		// list of files here has only the first.
		if exists && !known {
			if folded == nil {
				folded = make(map[string]string, len(s.baseline))
				for name := range s.baseline {
					folded[FoldPath(name)] = name
				}
			}
			if other, ok := folded[FoldPath(rel)]; ok && s.sameHere(other, rel) {
				failed = append(failed, rel+" (on this computer it is the same file as "+other+")")
				continue
			}
		}
		if here == hash {
			agreed(rel, hash)
			continue
		}
		// A folder by this name, or a file that cannot be read, is no version the next push
		// could send in its place.
		if exists && here == "" {
			failed = append(failed, rel+" (what has its name here is no file that can be read)")
			continue
		}
		// Changed here too since the two sides agreed: the edit here stays, and the next
		// push sends it. A file that is new on both sides is the same case.
		if exists && (here != base || !known) {
			conflicts = append(conflicts, rel)
			delete(wanted, rel)
			continue
		}
		if link := symlinkOnPath(abs, []string{s.host.Root()}); link != "" {
			failed = append(failed, rel+" (through a symbolic link)")
			continue
		}
		if s.runsHere(rel) {
			failed = append(failed, rel+" (it is executable here, so it is not replaced)")
			continue
		}
		if err := s.setAside(rel); err != nil {
			failed = append(failed, rel+" ("+err.Error()+")")
			continue
		}
		if err := s.host.fs.WriteFile(abs, b); err != nil {
			failed = append(failed, rel+" ("+err.Error()+")")
			continue
		}
		agreed(rel, hash)
		delete(s.stats, rel)
	}
	return s.syncNotes(conflicts, large, failed, strange), nil
}

func (s *SSH) syncNotes(conflicts, large, failed []string, strange int) (notes []string) {
	if fresh := s.fresh("conflict", conflicts); len(fresh) > 0 {
		notes = append(notes, fmt.Sprintf("Changed both here and on %s; the version here stays and replaces the other: %s.", s.opts.Host, listed(fresh)))
	}
	if fresh := s.fresh("large", large); len(fresh) > 0 {
		notes = append(notes, fmt.Sprintf("Too large to bring back from %s: %s.", s.opts.Host, listed(fresh)))
	}
	if fresh := s.fresh("failed", failed); len(fresh) > 0 {
		notes = append(notes, fmt.Sprintf("Could not be brought back from %s: %s.", s.opts.Host, listed(fresh)))
	}
	if strange > 0 {
		notes = append(notes, fmt.Sprintf("%s sent %d entries that were not asked for, and they were ignored. Its tar may not be what it should be.", s.opts.Host, strange))
	}
	return notes
}

// applyDeletes removes here what went from over there, when the file here is still what
// both sides agreed on. Much going at once is not applied: the copy there gets the
// files back at the next push.
func (s *SSH) applyDeletes(remote map[string]bool) []string {
	var gone []string
	for rel := range s.baseline {
		if !remote[rel] {
			gone = append(gone, rel)
		}
	}
	if gone = s.notRespelled(gone, remote); len(gone) == 0 {
		return nil
	}
	// Counted over the session too, or a little at a time would do the same.
	s.peakFiles = max(s.peakFiles, len(s.baseline))
	if total := s.deleted + len(gone); total > massDeleteCount && total > s.peakFiles/massDeleteShare {
		for _, rel := range gone {
			delete(s.baseline, rel)
		}
		return []string{fmt.Sprintf("%d files were deleted on %s, on top of %d earlier in this session, which was not applied here; they are copied back. Delete them here if that was meant.", len(gone), s.opts.Host, s.deleted)}
	}
	var held, kept, failed []string
	// Asked again: a transfer may have gone on for a while since.
	s.askDenied()
	for _, rel := range gone {
		base := s.baseline[rel]
		delete(s.baseline, rel)
		switch {
		case s.holdBack(rel):
			held = append(held, rel)
		case s.localHash(rel) != base:
			kept = append(kept, rel)
		default:
			if err := s.setAside(rel); err != nil {
				failed = append(failed, rel+" ("+err.Error()+")")
			} else if err := s.removeHere(rel); err != nil {
				failed = append(failed, rel+" ("+err.Error()+")")
			} else {
				s.deleted++
			}
			delete(s.stats, rel)
		}
	}
	var notes []string
	if fresh := s.fresh("heldgone", held); len(fresh) > 0 {
		notes = append(notes, fmt.Sprintf("Deleted on %s and kept here: %s.", s.opts.Host, listed(fresh)))
	}
	if fresh := s.fresh("keptgone", kept); len(fresh) > 0 {
		notes = append(notes, fmt.Sprintf("Deleted on %s but changed here, so kept: %s.", s.opts.Host, listed(fresh)))
	}
	if fresh := s.fresh("failedgone", failed); len(fresh) > 0 {
		notes = append(notes, fmt.Sprintf("Could not delete here what went on %s: %s.", s.opts.Host, listed(fresh)))
	}
	return notes
}

// setAside keeps a copy of a file about to be replaced or deleted from over there, in a
// folder of the session's, so what a command did to work not yet committed can be undone.
// With no room left the change does not happen.
func (s *SSH) setAside(rel string) error {
	if s.opts.SetAsideDir == "" {
		return nil
	}
	abs := filepath.Join(s.host.Root(), filepath.FromSlash(rel))
	fi, err := os.Lstat(abs)
	if err != nil || !fi.Mode().IsRegular() {
		return nil
	}
	if s.setAsideSize+fi.Size() > maxSetAside {
		return fmt.Errorf("the %d MB kept of what this session replaced is full", maxSetAside>>20)
	}
	b, err := s.readHere(abs)
	if err != nil {
		return err
	}
	s.setAsideSeq++
	dst := filepath.Join(s.opts.SetAsideDir, fmt.Sprintf("%06d", s.setAsideSeq), filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(dst), 0o700); err != nil {
		return err
	}
	if err := os.WriteFile(dst, b, 0o600); err != nil {
		return err
	}
	s.setAsideSize += fi.Size()
	return nil
}

// removeHere deletes a regular file of the project, never through a link.
func (s *SSH) removeHere(rel string) error {
	abs := filepath.Join(s.host.Root(), filepath.FromSlash(rel))
	if link := symlinkOnPath(abs, []string{s.host.Root()}); link != "" {
		return fmt.Errorf("through a symbolic link")
	}
	if err := s.opts.Guard.CheckWrite(abs); err != nil {
		return err
	}
	fi, err := os.Lstat(abs)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}
	if !fi.Mode().IsRegular() {
		return errors.New("not a regular file")
	}
	return os.Remove(abs)
}

// clearStale removes from a copy left by an earlier run what the project here does not
// have, unless the project ignores it, so that it does not come back as new. A build
// folder stays. Nothing is brought back: the project here is what counts at a start.
func (s *SSH) clearStale(ctx context.Context) error {
	lists, err := s.remoteFiles(ctx, "m0")
	if err != nil {
		return err
	}
	extra := map[string]bool{}
	for _, rel := range lists.all {
		if _, ok := s.baseline[rel]; !ok {
			extra[rel] = true
		}
	}
	if _, _, err := s.sift(ctx, extra); err != nil {
		return err
	}
	if len(extra) == 0 {
		return nil
	}
	return s.removeThere(ctx, slices.Collect(maps.Keys(extra)))
}

// initGit gives a copy with no repository one of its own, so that git status and diff
// work there against the start of the session. It is made there and never holds this
// project's history, remotes or credentials, and nothing comes back from it.
func (s *SSH) initGit(ctx context.Context) {
	s.script(ctx, 2*time.Minute, nil, `cd "$1" || exit 0
[ -e .git ] && exit 0
git init -q . || exit 0
git add -A >/dev/null 2>&1
git -c user.name=freeloop -c user.email=freeloop@invalid commit -q --no-verify -m "The session's start" >/dev/null 2>&1
exit 0`, s.work)
}
