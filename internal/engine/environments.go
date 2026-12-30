package engine

import (
	"errors"
	"fmt"
	"maps"
	goruntime "runtime"
	"slices"
	"strings"

	"github.com/FinanceNik/Freeloop/internal/config"
	"github.com/FinanceNik/Freeloop/internal/environment"
	"github.com/FinanceNik/Freeloop/internal/harness/builtin"
	"github.com/FinanceNik/Freeloop/internal/permission"
	"github.com/FinanceNik/Freeloop/internal/secrets"
)

// DefaultEnvironmentID is the environment every project starts with. It
// exists without a file; saving it writes environments/local.yaml.
const DefaultEnvironmentID = "local"

func defaultEnvironment() config.Environment {
	return config.Environment{ID: DefaultEnvironmentID, Name: "Local", Kind: "local"}
}

// EnvironmentInfo is an environment as the UI sees it: secret names, never
// secret values.
type EnvironmentInfo struct {
	ID            string            `json:"id"`
	Name          string            `json:"name"`
	Kind          string            `json:"kind"`
	Env           map[string]string `json:"env"`
	SecretNames   []string          `json:"secretNames"`
	DisabledTools []string          `json:"disabledTools"`
	DefaultMode   string            `json:"defaultMode"`
	// Rules come from the environment's file (SEC-002); edit them there.
	Rules []permission.Rule `json:"rules"`
	// Docker settings (ENV-005).
	Image        string `json:"image"`
	Devcontainer bool   `json:"devcontainer"`
	Setup        string `json:"setup"`
	Health       string `json:"health"`
	// Sandbox says how a local environment's commands are confined (ENV-009).
	Sandbox *config.Sandbox `json:"sandbox"`
	// The machine and folder of an SSH environment (ENV-008).
	Host      string `json:"host"`
	RemoteDir string `json:"remoteDir"`
	// SSHAgent false keeps the user's SSH agent from what a local environment runs.
	SSHAgent *bool `json:"sshAgent"`
	// Builtin is an environment every install has; deleting it only resets it.
	Builtin bool `json:"builtin"`
	// Missing says why a docker environment cannot run here.
	Missing string `json:"missing,omitempty"`
}

func envInfo(c config.Environment) EnvironmentInfo {
	names := slices.Sorted(maps.Keys(c.Secrets))
	env := c.Env
	if env == nil {
		env = map[string]string{}
	}
	tools := c.DisabledTools
	if tools == nil {
		tools = []string{}
	}
	rules := c.Rules
	if rules == nil {
		rules = []permission.Rule{}
	}
	info := EnvironmentInfo{ID: c.ID, Name: c.Name, Kind: c.Kind, Env: env, SecretNames: names, DisabledTools: tools, DefaultMode: c.DefaultMode, Rules: rules,
		Image: c.Image, Devcontainer: c.Devcontainer, Setup: c.Setup, Health: c.Health, Sandbox: c.Sandbox, Host: c.Host, RemoteDir: c.RemoteDir, SSHAgent: c.SSHAgent,
		Builtin: c.ID == DefaultEnvironmentID || c.ID == SandboxedEnvironmentID}
	if c.Kind == string(environment.KindDocker) {
		if _, err := environment.FindDocker(); err != nil {
			info.Missing = err.Error()
		}
	}
	return info
}

// envInfo is envInfo for this engine: a sandboxed environment on a system with no
// sandbox of its own needs Docker for every agent (ENV-012), as a docker one does.
func (e *Engine) envInfo(c config.Environment) EnvironmentInfo {
	info := envInfo(c)
	if e.boxed(c, builtin.ID, false).Boxed {
		if _, err := environment.FindDocker(); err != nil {
			info.Missing = noSandboxReason(goruntime.GOOS) + ", so the sandbox is a container, and " + err.Error()
		}
	}
	return info
}

func (e *Engine) loadEnvironments() {
	envs, issues, err := config.LoadEnvironments(e.dataDir)
	if err != nil {
		issues = append(issues, config.Issue{File: config.EnvironmentsDir, Message: err.Error()})
	}
	if !slices.ContainsFunc(envs, func(c config.Environment) bool { return c.ID == DefaultEnvironmentID }) {
		envs = append([]config.Environment{defaultEnvironment()}, envs...)
	}
	if i := slices.IndexFunc(envs, func(c config.Environment) bool { return c.ID == SandboxedEnvironmentID }); i < 0 {
		envs = slices.Insert(envs, 1, sandboxedEnvironment())
	} else if envs[i].Name == "Local, sandboxed" { // as it was called before ENV-012
		envs[i].Name = sandboxedEnvironment().Name
	}
	e.mu.Lock()
	e.envs = envs
	e.issues[issueEnvironments] = issues
	e.mu.Unlock()
	e.hostsChanged()
}

// usableEnvironment returns an environment whose settings may apply.
func (e *Engine) usableEnvironment(id string) (config.Environment, error) {
	c, err := e.environment(id)
	if err != nil {
		return c, err
	}
	if !e.environmentApproved(c) {
		return c, fmt.Errorf("the environment %s cannot be used: %s has not been approved as it is now; approve it in Settings", c.Name, environmentFile(c.ID))
	}
	return c, nil
}

func (e *Engine) environment(id string) (config.Environment, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if i := slices.IndexFunc(e.envs, func(c config.Environment) bool { return c.ID == id }); i >= 0 {
		return e.envs[i], nil
	}
	return config.Environment{}, fmt.Errorf("no environment %q", id)
}

// ListEnvironments returns every environment, the default first.
func (e *Engine) ListEnvironments() []EnvironmentInfo {
	e.mu.Lock()
	envs := slices.Clone(e.envs)
	e.mu.Unlock()
	out := make([]EnvironmentInfo, 0, len(envs))
	for _, c := range envs {
		out = append(out, e.envInfo(c))
	}
	return out
}

// SaveEnvironmentRequest adds or updates an environment. Secrets holds new
// values by name, written to the Keychain; a name with an empty value keeps
// the stored secret. RemoveSecrets deletes secrets by name.
type SaveEnvironmentRequest struct {
	ID            string            `json:"id"`
	Name          string            `json:"name"`
	Env           map[string]string `json:"env"`
	Secrets       map[string]string `json:"secrets"`
	RemoveSecrets []string          `json:"removeSecrets"`
	DisabledTools []string          `json:"disabledTools"`
	DefaultMode   string            `json:"defaultMode"`
	// Docker settings (ENV-005); Kind is local or docker.
	Kind      string `json:"kind"`
	Image     string `json:"image"`
	Host      string `json:"host"`
	RemoteDir string `json:"remoteDir"`
	// SSHAgent false keeps the user's SSH agent from what a local environment runs;
	// nil leaves it to them.
	SSHAgent     *bool  `json:"sshAgent"`
	Devcontainer bool   `json:"devcontainer"`
	Setup        string `json:"setup"`
	Health       string `json:"health"`
	// Sandbox is for a local environment (ENV-009).
	Sandbox *config.Sandbox `json:"sandbox"`
}

func secretRef(envID, name string) secrets.Ref {
	return secrets.Ref{Service: "freeloop", Account: "environments/" + envID + "/" + name}
}

// SaveEnvironment adds (empty ID) or updates an environment (ENV-002).
func (e *Engine) SaveEnvironment(req SaveEnvironmentRequest) (EnvironmentInfo, error) {
	req.Name = strings.TrimSpace(req.Name)
	if req.Name == "" {
		return EnvironmentInfo{}, errors.New("an environment needs a name")
	}
	e.mu.Lock()
	envs := slices.Clone(e.envs)
	e.mu.Unlock()

	var cur config.Environment
	// Saving one that waits for approval does not approve it, whatever the form
	// changed: only the Settings page says what it holds as a whole.
	approved := true
	if req.ID == "" {
		base := strings.Trim(slugChars.ReplaceAllString(strings.ToLower(req.Name), "-"), "-")
		if base == "" {
			base = "environment"
		}
		req.ID = base
		for n := 2; slices.ContainsFunc(envs, func(c config.Environment) bool { return c.ID == req.ID }); n++ {
			req.ID = fmt.Sprintf("%s-%d", base, n)
		}
		cur = config.Environment{ID: req.ID, Kind: "local"}
	} else {
		i := slices.IndexFunc(envs, func(c config.Environment) bool { return c.ID == req.ID })
		if i < 0 {
			return EnvironmentInfo{}, fmt.Errorf("no environment %q", req.ID)
		}
		cur = envs[i]
		approved = e.environmentApproved(cur)
	}

	// Rules are edited in the file; the form keeps them.
	kind := cur.Kind
	if req.Kind != "" {
		kind = req.Kind
	}
	next := config.Environment{ID: cur.ID, Name: req.Name, Kind: kind, DefaultMode: req.DefaultMode, Secrets: map[string]string{}, Rules: cur.Rules}
	if kind == string(environment.KindDocker) {
		next.Image, next.Devcontainer = strings.TrimSpace(req.Image), req.Devcontainer
		next.Setup, next.Health = strings.TrimSpace(req.Setup), strings.TrimSpace(req.Health)
	} else if kind == string(environment.KindSSH) {
		next.Host, next.RemoteDir = strings.TrimSpace(req.Host), strings.TrimSpace(req.RemoteDir)
		next.Setup, next.Health = strings.TrimSpace(req.Setup), strings.TrimSpace(req.Health)
	} else {
		if req.Sandbox != nil && req.Sandbox.Enabled {
			next.Sandbox = req.Sandbox
			next.Sandbox.Image = strings.TrimSpace(next.Sandbox.Image)
		}
		if req.SSHAgent != nil && !*req.SSHAgent {
			next.SSHAgent = req.SSHAgent
		}
	}
	if len(req.Env) > 0 {
		next.Env = map[string]string{}
		for k, v := range req.Env {
			next.Env[strings.TrimSpace(k)] = v
		}
	}
	if len(req.DisabledTools) > 0 {
		next.DisabledTools = slices.Sorted(slices.Values(slices.Compact(slices.Sorted(slices.Values(req.DisabledTools)))))
	}
	for k, v := range cur.Secrets {
		if !slices.Contains(req.RemoveSecrets, k) {
			next.Secrets[k] = v
		}
	}
	// Validate before touching the Keychain.
	for name := range req.Secrets {
		next.Secrets[strings.TrimSpace(name)] = secretRef(cur.ID, strings.TrimSpace(name)).String()
	}
	if len(next.Secrets) == 0 {
		next.Secrets = nil
	}
	if err := next.Validate(); err != nil {
		return EnvironmentInfo{}, err
	}
	for name, value := range req.Secrets {
		name = strings.TrimSpace(name)
		if value == "" {
			if _, had := cur.Secrets[name]; !had {
				return EnvironmentInfo{}, fmt.Errorf("secret %s needs a value", name)
			}
			continue
		}
		if err := e.secrets.Set(secretRef(cur.ID, name), value); err != nil {
			return EnvironmentInfo{}, fmt.Errorf("store secret %s in the Keychain: %w", name, err)
		}
		e.remember(value)
	}
	for _, name := range req.RemoveSecrets {
		if _, kept := next.Secrets[name]; !kept {
			if err := e.secrets.Delete(secretRef(cur.ID, name)); err != nil && !errors.Is(err, secrets.ErrNotFound) {
				return EnvironmentInfo{}, err
			}
		}
	}
	if err := e.writeEnvironment(next, approved); err != nil {
		return EnvironmentInfo{}, err
	}
	return e.envInfo(next), nil
}

// writeEnvironment saves next as the user has it, approved unless what it takes the place of
// still waits for that.
func (e *Engine) writeEnvironment(next config.Environment, approved bool) error {
	if err := config.SaveEnvironment(e.dataDir, next); err != nil {
		return err
	}
	if approved {
		mark, err := e.approvalMark(next.Fingerprint())
		if err == nil {
			err = e.addApprovals([]string{mark})
		}
		if err != nil {
			return err
		}
	}
	e.loadEnvironments()
	return nil
}

// DeleteEnvironment removes an environment and its secrets. Deleting the
// default environment resets it.
func (e *Engine) DeleteEnvironment(id string) error {
	c, err := e.environment(id)
	if err != nil {
		return err
	}
	for name := range c.Secrets {
		if err := e.secrets.Delete(secretRef(id, name)); err != nil && !errors.Is(err, secrets.ErrNotFound) {
			return err
		}
	}
	if err := config.DeleteEnvironment(e.dataDir, id); err != nil {
		return err
	}
	e.loadEnvironments()
	return nil
}

// resolveEnv returns the variables a session's processes get: the
// environment's variables plus its secrets, read from the Keychain now
// (ENV-004). Secret values are added to the redaction list.
func (e *Engine) resolveEnv(c config.Environment) (map[string]string, error) {
	vars := maps.Clone(c.Env)
	if vars == nil {
		vars = map[string]string{}
	}
	for name, ref := range c.Secrets {
		r, err := ownRef(ref, secretRef(c.ID, name))
		if err != nil {
			return nil, fmt.Errorf("environment %s: secret %s: %w", c.Name, name, err)
		}
		v, err := e.secrets.Get(r)
		if err != nil {
			return nil, fmt.Errorf("environment %s: read secret %s from the Keychain: %w", c.Name, name, err)
		}
		e.remember(v)
		vars[name] = v
	}
	return vars, nil
}
