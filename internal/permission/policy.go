package permission

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/FinanceNik/Freeloop/internal/environment"
)

// Policy holds the fixed path rules: locations no harness may read in any
// mode (SEC-013) and locations no harness may write in any mode (SEC-005).
type Policy struct {
	// neverRead is what is never written either; folded is the same as within compares
	// it, since a search asks about every file.
	neverRead, folded []string
	// shown is neverRead as written, one spelling each, for the policy page.
	shown []string
}

// NewPolicy builds the fixed rules for a user's home directory and the
// app's own data directory.
func NewPolicy(home, appDataDir string) *Policy {
	lib := filepath.Join(home, "Library")
	neverRead := []string{
		filepath.Join(home, ".ssh"),
		filepath.Join(home, ".gnupg"),
		filepath.Join(home, ".aws"),
		// Other programs' sign-ins. HRN-008: the app never reads these, and an
		// "allow always" must not cover them. A vendor's own agent reads its own
		// itself, not through here.
		filepath.Join(home, ".codex", "auth.json"),
		filepath.Join(home, ".gemini", "oauth_creds.json"),
		filepath.Join(home, ".gemini", "google_accounts.json"),
		filepath.Join(home, ".claude", ".credentials.json"),
		filepath.Join(home, ".claude.json"),
		filepath.Join(home, ".netrc"),
		filepath.Join(home, ".npmrc"),
		filepath.Join(home, ".pypirc"),
		filepath.Join(home, ".cargo", "credentials"),
		filepath.Join(home, ".cargo", "credentials.toml"),
		filepath.Join(home, ".git-credentials"),
		filepath.Join(home, ".config", "gh"),
		filepath.Join(home, ".config", "gcloud"),
		// rclone's remotes and the 1Password CLI's sign-ins, as on Windows (audit #36).
		filepath.Join(home, ".config", "rclone"),
		filepath.Join(home, ".config", "op"),
		filepath.Join(home, ".1password"),
		filepath.Join(home, ".docker", "config.json"),
		filepath.Join(home, ".kube"),
		filepath.Join(home, ".azure"),
		filepath.Join(lib, "Keychains"),
		filepath.Join(lib, "Cookies"),
		filepath.Join(lib, "Safari"),
		filepath.Join(lib, "Application Support", "Google", "Chrome"),
		filepath.Join(lib, "Application Support", "BraveSoftware"),
		filepath.Join(lib, "Application Support", "Microsoft Edge"),
		filepath.Join(lib, "Application Support", "Arc"),
		filepath.Join(lib, "Application Support", "Firefox"),
		// 1Password's app and its CLI share their store here.
		filepath.Join(lib, "Group Containers", "2BUA8C4S2C.com.1password"),
	}
	// Linux's equivalents: the keyrings, the browsers' profiles with their cookies and saved
	// logins, including the Snap and Flatpak copies, and the password managers' stores.
	// Both sets are always in, whatever the system: a path of the other system's is
	// harmless where it does not exist, and one rule list that does not depend on where
	// it runs is simpler to read, test and hand to a sandbox than two.
	neverRead = append(neverRead,
		filepath.Join(home, ".local", "share", "keyrings"),
		filepath.Join(home, ".local", "share", "kwalletd"),
		filepath.Join(home, ".mozilla"),
		filepath.Join(home, ".config", "google-chrome"),
		filepath.Join(home, ".config", "chromium"),
		filepath.Join(home, ".config", "BraveSoftware"),
		filepath.Join(home, ".config", "microsoft-edge"),
		filepath.Join(home, ".config", "vivaldi"),
		filepath.Join(home, ".config", "opera"),
		filepath.Join(home, "snap", "firefox"),
		filepath.Join(home, "snap", "chromium"),
		filepath.Join(home, ".var", "app", "org.mozilla.firefox"),
		filepath.Join(home, ".var", "app", "com.google.Chrome"),
		filepath.Join(home, ".var", "app", "org.chromium.Chromium"),
		filepath.Join(home, ".pki"),
		filepath.Join(home, ".password-store"),
		filepath.Join(home, ".config", "Bitwarden"),
		filepath.Join(home, ".config", "KeePassXC"),
		appDataDir,
	)
	neverRead = append(neverRead, windowsSecrets(home, os.Getenv("APPDATA"), os.Getenv("LOCALAPPDATA"))...)
	p := &Policy{shown: neverRead}
	for _, d := range neverRead {
		p.neverRead = append(p.neverRead, canonical(d)...)
	}
	for _, d := range p.neverRead {
		p.folded = append(p.folded, folded(d))
	}
	return p
}

// windowsSecrets are Windows' equivalents (NFR-XPLAT-003): the credential and vault
// stores, DPAPI's master keys, which decrypt everything else DPAPI protects, the
// certificates' private keys, the browsers' profiles under AppData, and the tools that
// keep their sign-ins there rather than in a dot folder (.ssh, .aws, .azure, .docker
// and the like are in the home folder on Windows too, and listed above). AppData is
// below the home folder unless an administrator moved it, in which case roaming and
// local, from %APPDATA% and %LOCALAPPDATA%, are added as well. Like Linux's, these are
// in on every system.
func windowsSecrets(home, roaming, local string) []string {
	roamings := []string{filepath.Join(home, "AppData", "Roaming")}
	if roaming != "" && filepath.IsAbs(roaming) && filepath.Clean(roaming) != roamings[0] {
		roamings = append(roamings, filepath.Clean(roaming))
	}
	locals := []string{filepath.Join(home, "AppData", "Local")}
	if local != "" && filepath.IsAbs(local) && filepath.Clean(local) != locals[0] {
		locals = append(locals, filepath.Clean(local))
	}
	out := []string{filepath.Join(home, "_netrc")}
	for _, r := range roamings {
		for _, rel := range [][]string{
			{"Microsoft", "Credentials"}, {"Microsoft", "Protect"}, {"Microsoft", "Vault"},
			{"Microsoft", "Crypto"}, {"Microsoft", "SystemCertificates"},
			{"Mozilla"}, {"Thunderbird"}, {"Opera Software"}, {"Bitwarden"}, {"KeePassXC"}, {"1Password"},
			{"GitHub CLI"}, {"gcloud"}, {"rclone"},
		} {
			out = append(out, filepath.Join(append([]string{r}, rel...)...))
		}
	}
	for _, l := range locals {
		for _, rel := range [][]string{
			{"Microsoft", "Credentials"}, {"Microsoft", "Vault"}, {"Microsoft", "Edge"},
			{"Google", "Chrome"}, {"Chromium"}, {"BraveSoftware"}, {"Vivaldi"}, {"Mozilla"},
			{"1Password"}, {"Bitwarden"},
		} {
			out = append(out, filepath.Join(append([]string{l}, rel...)...))
		}
	}
	return out
}

// NeverRead lists the locations nothing may read, in all their spellings, for a
// sandbox to hold too (ENV-009).
func (p *Policy) NeverRead() []string { return slices.Clone(p.neverRead) }

// Protected lists the locations nothing may read or write, one spelling each (SEC-018).
func (p *Policy) Protected() []string { return slices.Clone(p.shown) }

// canonical returns the spellings of p that checks must cover.
func canonical(p string) []string { return environment.Spellings(p) }

// canonicalAll returns the spellings of each of folders, in their order.
func canonicalAll(folders []string) []string {
	var out []string
	for _, f := range folders {
		out = append(out, canonical(f)...)
	}
	return out
}

// within reports whether p is dir or inside it, spelled as macOS volumes
// compare names, so ~/.SSH is ~/.ssh and .GIT is .git (environment.FoldPath), and
// /System/Volumes/Data/Users/me is /Users/me (environment.Unaliased). Both are
// cleaned first, so on Windows C:/p/x is C:\p\x, whoever spelled it.
func within(p, dir string) bool { return withinAny(p, []string{dir}) }

func withinAny(p string, dirs []string) bool {
	p = folded(p)
	return slices.ContainsFunc(dirs, func(d string) bool { return foldedWithin(p, folded(d)) })
}

func folded(p string) string { return environment.FoldPath(environment.Unaliased(filepath.Clean(p))) }

func foldedWithin(p, dir string) bool {
	rest, ok := strings.CutPrefix(p, dir)
	return ok && (rest == "" || rest[0] == filepath.Separator)
}

// never reports a location nothing may read or write.
func (p *Policy) never(path string) bool {
	f := folded(path)
	return slices.ContainsFunc(p.folded, func(dir string) bool { return foldedWithin(f, dir) })
}

// readRefusal explains why p may never be read, or returns "".
func (p *Policy) readRefusal(path string) string {
	if p.never(path) {
		return fmt.Sprintf("%s is a protected location and is never readable", path)
	}
	return ""
}

// writeRefusal explains why path may never be written in a session whose folders are
// folders, its own first and then those added to it (ENV-011), or returns "". Each
// folder has the same floor.
func (p *Policy) writeRefusal(folders []string, path string) string {
	roots := canonicalAll(folders)
	switch {
	case p.never(path):
		return fmt.Sprintf("%s is a protected location and is never writable", path)
	case !withinAny(path, roots) && len(folders) == 1:
		return fmt.Sprintf("%s is outside the project root %s", path, folders[0])
	case !withinAny(path, roots):
		return fmt.Sprintf("%s is outside the session's folders %s", path, strings.Join(folders, ", "))
	}
	// At any depth: a nested repository's config runs when git starts in it, and
	// the project's Freeloop settings can add hooks, which run commands; only the
	// user edits them (EXT-005, SEC-006). A nested .freeloop is the settings of a
	// project opened there.
	gitDir, settings := environment.FoldPath(".git"), environment.FoldPath(ProjectSettingsDir)
	for _, part := range pathParts(roots, path) {
		switch {
		case part == gitDir || shortNameOf(part, gitDir):
			return fmt.Sprintf("%s is inside .git", path)
		case part == settings || shortNameOf(part, settings):
			return fmt.Sprintf("%s is inside %s, the project's FreeLoop settings, which only you edit", path, ProjectSettingsDir)
		}
	}
	return ""
}

// pathParts returns path's names below whichever root it is in, the first that holds
// it, folded, and each as Windows reads it (ntfsName).
func pathParts(roots []string, path string) []string {
	fp := environment.FoldPath(environment.Unaliased(path))
	for _, r := range roots {
		fr := environment.FoldPath(r)
		if strings.HasPrefix(fp, fr+string(filepath.Separator)) {
			parts := strings.Split(fp[len(fr)+1:], string(filepath.Separator))
			for i, part := range parts {
				parts[i] = ntfsName(part)
			}
			return parts
		}
	}
	return nil
}

// ntfsName is the folder or file a name opens on Windows: without a stream after a
// colon (.git::$INDEX_ALLOCATION is .git, and .git:x is a stream of it), and without
// the trailing dots and spaces Windows drops (.git. is .git). It is applied on every
// system: a Mac's SMB share of a Windows disk reads names so too, and elsewhere no one
// names a folder so, so reading them as the name they spell costs nothing.
func ntfsName(part string) string {
	if i := strings.IndexByte(part, ':'); i >= 0 {
		part = part[:i]
	}
	if t := strings.TrimRight(part, ". "); t != "" {
		return t
	}
	return part
}

// shortName is an 8.3 short name: GIT~1, or GI3F2A~1 once there are a few.
var shortName = regexp.MustCompile(`^([^~]{1,6})~[0-9]+(\.[^.]*)?$`)

// shortNameOf reports a folded part that may be Windows' 8.3 short name for the folded
// name. A short name keeps at least the first two characters of the name without its
// leading dots, so one starting with those may be it. Another folder's short name that
// starts the same way is caught too and is refused or asks, the safe side; elsewhere
// than on Windows such names are rare.
func shortNameOf(part, name string) bool {
	m := shortName.FindStringSubmatch(part)
	if m == nil {
		return false
	}
	n := strings.TrimLeft(name, ".")
	return n != "" && strings.HasPrefix(n, m[1][:min(2, len(m[1]))])
}

// ActedOnLater are the project files something outside a session later reads and
// runs: editors, direnv, commit hooks and other agents. Writing one is not an
// ordinary edit, so accept-edits mode asks, and a sandbox keeps them read-only. Each
// is a name or a few names with slashes, each name a glob, matched at any depth
// (environment.PartsMatch).
var ActedOnLater = append([]string{
	".devcontainer", ".devcontainer.json", ".mcp.json", ".envrc", ".vscode", ".idea", ".husky", ".githooks",
	".pre-commit-config.yaml", ".claude", ".gemini", ".codex", ".goose", ".opencode", "opencode.json", ".cursor",
	".windsurf", ".continue", ".zed", ".mise.toml", ".tool-versions", ".nvim.lua", ".nvimrc", ".exrc", ".cargo",
	// What the next session obeys, and what CI runs with the repository's secrets after
	// a push. The SSH sync held these back already; TestActedOnLaterCoversTheSync keeps
	// the two lists one (SEC-005).
	"AGENTS.md", "CLAUDE.md", "GEMINI.md", ".agents", ".github",
	// Codex's, Claude Code's and goose's own instruction files, and HEAD, which makes
	// a folder a bare repository whose config git obeys (security audit, 2026-12-14).
	"AGENTS.override.md", "CLAUDE.local.md", ".goosehints", "HEAD", ".gitlab", ".gitlab-ci.yml", ".circleci", ".travis.yml",
	".gitattributes", ".gitmodules", ".lfsconfig", ".direnv", ".mise", "mise.toml", ".bundle", ".yarn", ".yarnrc",
	".yarnrc.yml", ".pnpmfile.cjs", ".mvn", ".bazelrc", "gradle.properties", ".pylintrc", "pylintrc",
	// Mercurial's repository, whose hgrc names hooks; the other hook runners (lefthook's
	// files are added below), and mise's other files.
	".hg", ".lefthook", ".huskyrc", ".huskyrc.*", "husky.config.*", ".lintstagedrc", ".lintstagedrc.*", "lint-staged.config.*",
	".rtx.toml", "mise.*.toml", ".mise.*.toml", "mise/config.toml", "mise/config.*.toml", ".config/mise", ".config/mise.*.toml",
}, environment.LefthookFiles()...)

// ReadFromSubfolders are those of ActedOnLater that something reads in any folder of a
// project, not only at its top: AGENTS.md, which the built-in agent loads beside the
// files it touches, and Codex's AGENTS.override.md, Claude Code's CLAUDE.md and
// CLAUDE.local.md, Gemini CLI's GEMINI.md, goose's .goosehints and direnv's .envrc. A
// sandbox keeps these at any depth and the rest at the top (OQ-060).
var ReadFromSubfolders = []string{"AGENTS.md", "AGENTS.override.md", "CLAUDE.md", "CLAUDE.local.md", "GEMINI.md", ".goosehints", ".envrc"}

// actedOn reports a path that is or is inside one of ActedOnLater, in any of folders.
func (p *Policy) actedOn(folders []string, paths []string) bool {
	roots := canonicalAll(folders)
	for _, path := range paths {
		parts := pathParts(roots, path)
		if len(parts) == 0 {
			continue
		}
		// At any depth: opening a subfolder as a project makes its files active.
		if environment.PartsMatch(parts, ActedOnLater) {
			return true
		}
		for _, name := range ActedOnLater {
			folded := environment.FoldPath(name)
			if slices.ContainsFunc(parts, func(part string) bool { return shortNameOf(part, folded) }) {
				return true
			}
		}
	}
	return false
}

// secret reports a path inside one of folders whose name says it holds secrets, as
// the SSH sync judges it (SEC-005): reading one goes to the model, so the user decides.
func (p *Policy) secret(folders []string, paths []string) bool {
	roots := canonicalAll(folders)
	for _, path := range paths {
		if parts := pathParts(roots, path); len(parts) > 0 && environment.SecretPath(strings.Join(parts, "/")) {
			return true
		}
	}
	return false
}

// ProjectSettingsDir is a project's Freeloop settings folder; harnesses may
// read it but never write it.
const ProjectSettingsDir = ".freeloop"

// inside reports a path in one of folders.
func (p *Policy) inside(folders []string, path string) bool {
	return withinAny(path, canonicalAll(folders))
}

// Guard returns the environment.Guard for a session rooted at root. It is the
// last line: the broker refuses the same paths before a tool runs, and the
// guard stops anything that reaches the file system regardless.
func (p *Policy) Guard(root string) environment.Guard {
	return guard{p: p, root: root}
}

// GuardFolders is Guard for a session that may have folders added to it (ENV-011):
// added is asked at every write, so a folder added or removed holds at the next one.
func (p *Policy) GuardFolders(root string, added func() []string) environment.Guard {
	return guard{p: p, root: root, added: added}
}

type guard struct {
	p     *Policy
	root  string
	added func() []string
}

// folders are the session's folders now, its own first.
func (g guard) folders() []string {
	if g.added == nil {
		return []string{g.root}
	}
	return append([]string{g.root}, g.added()...)
}

func (g guard) CheckRead(path string) error {
	if why := g.p.readRefusal(path); why != "" {
		return fmt.Errorf("%w: %s", environment.ErrProtected, why)
	}
	return nil
}

func (g guard) CheckWrite(path string) error {
	if why := g.p.writeRefusal(g.folders(), path); why != "" {
		return fmt.Errorf("%w: %s", environment.ErrProtected, why)
	}
	return nil
}
