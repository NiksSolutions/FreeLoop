package engine

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path"
	"path/filepath"
	"regexp"
	goruntime "runtime"
	"slices"
	"strings"
	"time"

	"github.com/FinanceNik/Freeloop/internal/config"
	"github.com/FinanceNik/Freeloop/internal/environment"
	"github.com/FinanceNik/Freeloop/internal/netguard"
)

// Agents from an ACP agent registry (HRN-015). The index is a JSON file listing
// agents, each run as an npm package, a Python package or a program per system. As
// with the MCP registry, its address is the user's to set, so nothing connects
// until then, and what it lists is text from strangers: an agent is added only as
// the user saw it, pinned to its version, and a program only with the SHA-256 the
// index gives for it. The index signs nothing, and the agents were not tried with
// Freeloop, so each says so: it may run commands and edit files itself, without
// asking, as an external agent's own process is never confined.

// OfficialAgentRegistry is what Settings offers to fill in.
const OfficialAgentRegistry = "https://cdn.agentclientprotocol.com/registry/v1/latest/registry.json"

// RegistryAgent is one agent of the registry, and how it would run here.
type RegistryAgent struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Version     string `json:"version"`
	Description string `json:"description"`
	Repository  string `json:"repository,omitempty"`
	License     string `json:"license,omitempty"`
	// How is npx, uvx or binary: the one way it would run here.
	How string `json:"how,omitempty"`
	// Package is the npm or Python package, pinned; Archive and SHA256 are a
	// program's download, and Command the program in it.
	Package string            `json:"package,omitempty"`
	Archive string            `json:"archive,omitempty"`
	SHA256  string            `json:"sha256,omitempty"`
	Command string            `json:"command,omitempty"`
	Args    []string          `json:"args"`
	Env     map[string]string `json:"env"`
	// Unavailable says why it cannot be added here.
	Unavailable string `json:"unavailable,omitempty"`
	// BuiltIn is set when a preset that ships with the app runs it already.
	BuiltIn bool `json:"builtIn"`
	// Added is the version added from the registry, if it was.
	Added string `json:"added,omitempty"`
	// Digest is of how it would run: AddRegistryAgent takes it back and adds the
	// agent only while the registry still says that.
	Digest string `json:"digest"`
}

type registryIndex struct {
	Agents []registryEntry `json:"agents"`
}

type registryEntry struct {
	ID           string `json:"id"`
	Name         string `json:"name"`
	Version      string `json:"version"`
	Description  string `json:"description"`
	Repository   string `json:"repository"`
	License      string `json:"license"`
	Distribution struct {
		NPX    *registryDist           `json:"npx"`
		UVX    *registryDist           `json:"uvx"`
		Binary map[string]registryDist `json:"binary"`
	} `json:"distribution"`
}

// registryDist is a package (npx, uvx) or one system's program (binary).
type registryDist struct {
	Package string            `json:"package"`
	Archive string            `json:"archive"`
	Cmd     string            `json:"cmd"`
	SHA256  string            `json:"sha256"`
	Args    []string          `json:"args"`
	Env     map[string]string `json:"env"`
}

var (
	registryAgentID = regexp.MustCompile(`^[a-z][a-z0-9-]*$`)
	pythonPackage   = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*$`)
	archiveSHA256   = regexp.MustCompile(`^[0-9a-f]{64}$`)
)

// registryPlatform is this system as the registry names it; Linux's is the glibc
// build, which the app itself needs.
func registryPlatform(goos, goarch string) string {
	arch := map[string]string{"arm64": "aarch64", "amd64": "x86_64"}[goarch]
	if arch == "" {
		return ""
	}
	return goos + "-" + arch
}

// archiveKind is how an archive's address says to unpack it: tree, binary, or ""
// for an installer the app does not run.
func archiveKind(address string) string {
	u, err := url.Parse(address)
	if err != nil {
		return ""
	}
	name := strings.ToLower(path.Base(u.Path))
	for _, ext := range []string{".zip", ".tar.gz", ".tgz", ".tar.bz2", ".tbz2"} {
		if strings.HasSuffix(name, ext) {
			return "tree"
		}
	}
	for _, ext := range []string{".dmg", ".pkg", ".deb", ".rpm", ".msi", ".appimage", ".tar.xz", ".7z"} {
		if strings.HasSuffix(name, ext) {
			return ""
		}
	}
	return "binary"
}

// npmPinned reports a package spelled name@version, the version pinned.
func npmPinned(pkg string) (name string, ok bool) {
	i := strings.LastIndex(pkg, "@")
	if i <= 0 {
		return "", false
	}
	name, version := pkg[:i], pkg[i+1:]
	return name, registryPackage.MatchString(name) && registryVersion.MatchString(version)
}

// pythonPinned reports a package spelled name==version.
func pythonPinned(pkg string) bool {
	name, version, ok := strings.Cut(pkg, "==")
	return ok && pythonPackage.MatchString(name) && registryVersion.MatchString(version)
}

// plainCommand is a program's path inside its archive, without ./ and never
// leaving it.
func plainCommand(cmd string) (string, bool) {
	cmd = strings.TrimPrefix(strings.ReplaceAll(cmd, `\`, "/"), "./")
	return cmd, cmd != "" && !path.IsAbs(cmd) && !strings.Contains(cmd, ":") && path.Clean(cmd) == cmd && cmd != ".." && !strings.HasPrefix(cmd, "../")
}

// describe turns an entry into how it would run on goos/goarch, or why it cannot.
func describe(en registryEntry, builtins []config.HarnessPreset, goos, goarch string) RegistryAgent {
	a := RegistryAgent{ID: en.ID, Name: strings.TrimSpace(en.Name), Version: en.Version, Description: strings.TrimSpace(en.Description), Repository: en.Repository, License: en.License}
	pick := func(how string, d registryDist) {
		a.How, a.Package, a.Archive, a.SHA256, a.Args, a.Env = how, d.Package, d.Archive, d.SHA256, d.Args, d.Env
		if how == "binary" {
			a.Command, _ = plainCommand(d.Cmd)
		}
	}
	bin, hasBin := en.Distribution.Binary[registryPlatform(goos, goarch)]
	switch {
	case !registryAgentID.MatchString(en.ID) || a.Name == "" || !registryVersion.MatchString(en.Version):
		a.Unavailable = "its entry is not one the app can read"
	case en.Distribution.NPX != nil:
		pick("npx", *en.Distribution.NPX)
		if _, ok := npmPinned(a.Package); !ok {
			a.Unavailable = "its npm package is not pinned to a version"
		}
	case hasBin:
		pick("binary", bin)
		_, plain := plainCommand(bin.Cmd)
		switch u, err := url.Parse(bin.Archive); {
		case !archiveSHA256.MatchString(bin.SHA256):
			a.Unavailable = "its download has no SHA-256 in the registry, so it cannot be checked"
		case err != nil || u.Scheme != "https":
			a.Unavailable = "its download is not at an https address"
		case archiveKind(bin.Archive) == "":
			a.Unavailable = "its download is an installer, which the app does not run"
		case !plain:
			a.Unavailable = "its program's path leaves its download"
		}
	case en.Distribution.UVX != nil:
		pick("uvx", *en.Distribution.UVX)
		if !pythonPinned(a.Package) {
			a.Unavailable = "its Python package is not pinned to a version"
		}
	case len(en.Distribution.Binary) > 0:
		a.Unavailable = "it has no program for this system"
	default:
		a.Unavailable = "it lists no way to run it the app knows"
	}
	name, _ := npmPinned(a.Package)
	for _, p := range builtins {
		if p.ID == en.ID || name != "" && slices.ContainsFunc(p.Args, func(arg string) bool { n, _ := npmPinned(arg); return n == name }) {
			a.BuiltIn = true
		}
	}
	b, _ := json.Marshal([]any{a.How, a.Package, a.Archive, a.SHA256, a.Command, a.Args, a.Env, a.Version})
	sum := sha256.Sum256(b)
	a.Digest = hex.EncodeToString(sum[:])
	return a
}

// AgentRegistryAddress is the registry the user set, if any.
func (e *Engine) AgentRegistryAddress() string { return e.Config().Agents.RegistryURL }

// SetAgentRegistryAddress keeps a registry index's address; empty forgets it.
func (e *Engine) SetAgentRegistryAddress(address string) error {
	address = strings.TrimSpace(address)
	if err := checkAddress("the agent registry address", address); err != nil {
		return err
	}
	if address != "" && !registryAddress(address) {
		return fmt.Errorf("%q is not an https address", address)
	}
	_, err := e.chooseSettings(func(c *config.Config) { c.Agents.RegistryURL = address }, config.AddressFingerprint("agents.registryURL", address))
	return err
}

// AgentRegistry lists the agents of the registry the user set, with how each would
// run here.
func (e *Engine) AgentRegistry(ctx context.Context) ([]RegistryAgent, error) {
	entries, err := e.registryEntries(ctx)
	if err != nil {
		return nil, err
	}
	e.mu.Lock()
	presets := slices.Clone(e.presets)
	e.mu.Unlock()
	var builtins []config.HarnessPreset
	for _, p := range presets {
		if p.Builtin {
			builtins = append(builtins, p)
		}
	}
	out := make([]RegistryAgent, 0, len(entries))
	for _, en := range entries {
		a := describe(en, builtins, goruntime.GOOS, goruntime.GOARCH)
		if i := slices.IndexFunc(presets, func(p config.HarnessPreset) bool { return p.ID == en.ID && !p.Builtin }); i >= 0 {
			if r := presets[i].Registry; r != nil {
				a.Added = r.Version
			} else if !a.BuiltIn {
				a.Unavailable = fmt.Sprintf("a harness %s of your own exists", en.ID)
			}
		}
		out = append(out, a)
	}
	slices.SortFunc(out, func(x, y RegistryAgent) int { return strings.Compare(strings.ToLower(x.Name), strings.ToLower(y.Name)) })
	return out, nil
}

func (e *Engine) registryEntries(ctx context.Context) ([]registryEntry, error) {
	address := e.Config().Agents.RegistryURL
	switch {
	case address == "":
		return nil, errors.New("set an agent registry address in Settings first")
	case netguard.LocalOnly():
		return nil, errors.New("the app is set to connect to nothing but this computer")
	case !registryAddress(address):
		return nil, fmt.Errorf("%q is not an https address", address)
	case !e.commandApproved(config.AddressFingerprint("agents.registryURL", address)):
		return nil, fmt.Errorf("%s has not been approved; approve it in Settings, or enter it here again", address)
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/json")
	// Redirects stay public, or on the registry's own computer (issue 116).
	res, err := serverClient(address, registryTransport()).Do(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("the agent registry answered %s", res.Status)
	}
	var idx registryIndex
	if err := json.NewDecoder(io.LimitReader(res.Body, maxRegistryPage)).Decode(&idx); err != nil {
		return nil, fmt.Errorf("the agent registry's answer is not an index: %w", err)
	}
	return idx.Agents, nil
}

// AddRegistryAgent adds the registry's agent id as a preset, or updates it to the
// registry's version, if the registry still lists it as seen, its Digest: a
// program is downloaded from its publisher and kept only with the SHA-256 the
// registry gives. The user asked for it just now, so it is approved as it is.
func (e *Engine) AddRegistryAgent(ctx context.Context, id, seen string) (HarnessInfo, error) {
	list, err := e.AgentRegistry(ctx)
	if err != nil {
		return HarnessInfo{}, err
	}
	i := slices.IndexFunc(list, func(a RegistryAgent) bool { return a.ID == id })
	switch {
	case i < 0:
		return HarnessInfo{}, fmt.Errorf("the registry no longer lists %s", id)
	case list[i].Digest != seen:
		return HarnessInfo{}, fmt.Errorf("the registry changed %s since it was shown; look at it again", list[i].Name)
	case list[i].BuiltIn:
		return HarnessInfo{}, fmt.Errorf("%s comes with Freeloop already", list[i].Name)
	case list[i].Unavailable != "":
		return HarnessInfo{}, fmt.Errorf("%s cannot be added: %s", list[i].Name, list[i].Unavailable)
	}
	a := list[i]
	before, err := e.preset(id)
	had := err == nil
	p := config.HarnessPreset{
		ID: a.ID, Name: a.Name, Description: a.Description, Env: a.Env,
		Notes:    fmt.Sprintf("From the ACP agent registry, version %s. Not tried with Freeloop: it may run commands and edit files itself, without asking.", a.Version),
		Registry: &config.RegistrySource{ID: a.ID, Version: a.Version},
	}
	switch a.How {
	case "npx":
		p.Command, p.Args = "npx", append([]string{"-y", a.Package}, a.Args...)
	case "uvx":
		p.Command, p.Args = "uvx", append([]string{a.Package}, a.Args...)
	case "binary":
		program, err := e.fetchAgent(ctx, a)
		if err != nil {
			return HarnessInfo{}, err
		}
		p.Command, p.Args = program, a.Args
		p.Registry.Archive, p.Registry.SHA256 = a.Archive, a.SHA256
	}
	if err := config.SavePreset(e.dataDir, p); err != nil {
		return HarnessInfo{}, err
	}
	e.loadPresets()
	e.loadProfiles()
	saved, err := e.preset(id)
	if err == nil {
		var mark string
		if mark, err = e.approvalMark(saved.Fingerprint()); err == nil {
			err = e.addApprovals([]string{mark})
		}
	}
	if err != nil {
		return HarnessInfo{}, err
	}
	// An update leaves no program of the version it replaced.
	if had && before.Registry != nil && before.Registry.Version != a.Version {
		environment.RemoveCache(e.agentFolder(id, before.Registry.Version))
	}
	for _, h := range e.ListHarnesses() {
		if h.ID == id {
			return h, nil
		}
	}
	return HarnessInfo{}, fmt.Errorf("%s was added but is not listed", a.Name)
}

// agentFolder is where a registry agent's program of version is kept.
func (e *Engine) agentFolder(id, version string) string {
	return e.appCache("agents", id+"-"+version)
}

// fetchAgent downloads a's program and returns its path; nothing is kept unless it
// is the file the registry's SHA-256 names.
func (e *Engine) fetchAgent(ctx context.Context, a RegistryAgent) (string, error) {
	if netguard.LocalOnly() {
		return "", errors.New("the app is set to connect to nothing but this computer")
	}
	dir := e.agentFolder(a.ID, a.Version)
	download := dir + ".download"
	ctx, cancel := context.WithTimeout(ctx, 10*time.Minute)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, a.Archive, nil)
	if err != nil {
		return "", err
	}
	res, err := agentDownloads().Do(req)
	if err != nil {
		return "", fmt.Errorf("download %s: %w", a.Name, err)
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return "", fmt.Errorf("download %s: the server answered %s", a.Name, res.Status)
	}
	if err := environment.SaveDownload(download, res.Body, 0, a.SHA256, nil); err != nil {
		if errors.Is(err, environment.ErrNotPinned) {
			return "", fmt.Errorf("the download of %s is not the file the registry names by its SHA-256, so it was not kept", a.Name)
		}
		return "", err
	}
	defer environment.RemoveFile(download)
	program := filepath.Join(dir, filepath.FromSlash(a.Command))
	if archiveKind(a.Archive) == "binary" {
		program = filepath.Join(dir, path.Base(a.Command))
		err = environment.InstallBinary(dir, download, path.Base(a.Command))
	} else {
		err = environment.UnpackTree(dir, download, "")
	}
	if err != nil {
		return "", err
	}
	if !environment.IsFile(program) || !environment.Within(program, dir) {
		environment.RemoveCache(dir)
		return "", fmt.Errorf("%s's download has no %s", a.Name, a.Command)
	}
	if err := environment.MarkExecutable(program); err != nil {
		return "", err
	}
	return program, nil
}

// agentDownloads fetches a program from its publisher, through redirects such as a
// release's to its storage; tests replace it.
var agentDownloads = func() *http.Client { return http.DefaultClient }

// RemoveRegistryAgent removes an agent added from the registry, its preset and its
// program; a preset of the app's or of the user's own is never touched.
func (e *Engine) RemoveRegistryAgent(id string) error {
	p, err := e.preset(id)
	if err != nil {
		return err
	}
	if p.Builtin || p.Registry == nil {
		return fmt.Errorf("%s was not added from the agent registry", p.Name)
	}
	if err := config.RemovePreset(e.dataDir, id); err != nil {
		return err
	}
	environment.RemoveCache(e.agentFolder(id, p.Registry.Version))
	e.loadPresets()
	e.loadProfiles()
	return nil
}
