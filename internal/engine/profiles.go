package engine

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"unicode"

	"go.yaml.in/yaml/v3"

	"github.com/FinanceNik/Freeloop/internal/config"
	"github.com/FinanceNik/Freeloop/internal/event"
	"github.com/FinanceNik/Freeloop/internal/harness/builtin"
	"github.com/FinanceNik/Freeloop/internal/session"
)

// Profiles (HRN-003) live in profiles/<id>.yaml. The built-in default
// applies when no default.yaml exists, so every session has a profile.

func (e *Engine) loadProfiles() {
	list, issues, err := config.LoadProfiles(e.dataDir, builtin.ToolNames())
	if err != nil {
		issues = append(issues, config.Issue{File: config.ProfilesDir, Message: err.Error()})
	}
	if !slices.ContainsFunc(list, func(p config.Profile) bool { return p.ID == config.DefaultProfileID }) {
		list = append([]config.Profile{config.BuiltinDefaultProfile()}, list...)
	}
	list = append(list, e.presetProfiles(list)...)
	e.mu.Lock()
	e.profiles = list
	e.issues[issueProfiles] = issues
	e.mu.Unlock()
}

// ListProfiles returns every profile, the default first.
func (e *Engine) ListProfiles() []config.Profile {
	e.mu.Lock()
	defer e.mu.Unlock()
	return slices.Clone(e.profiles)
}

// profileFor returns the profile with id for a session in project: a
// project profile (from a trusted project's .freeloop/profiles/) when id
// has the project prefix, else an app profile; "" is the default.
func (e *Engine) profileFor(project session.Project, id string) (config.Profile, error) {
	if strings.HasPrefix(id, config.ProjectProfilePrefix) {
		for _, p := range e.projectConfig(project).Profiles {
			if p.ID == id {
				return p, nil
			}
		}
		return config.Profile{}, fmt.Errorf("no profile %q in %s; the project may be untrusted, or the file deleted or invalid", id, project.Root)
	}
	return e.profile(id)
}

// profile returns the app profile with id; "" is the default.
func (e *Engine) profile(id string) (config.Profile, error) {
	if id == "" {
		id = config.DefaultProfileID
	}
	if id == TourProfileID {
		return tourProfile(), nil
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	for _, p := range e.profiles {
		if p.ID == id {
			return p, nil
		}
	}
	return config.Profile{}, fmt.Errorf("no profile %q; it may have been deleted or have errors (see the problems listed in the app)", id)
}

// SaveProfile writes a profile and reloads the list.
func (e *Engine) SaveProfile(p config.Profile) (config.Profile, error) {
	if p.ID == TourProfileID {
		return config.Profile{}, fmt.Errorf("%q is the demo's own profile; choose another ID", p.ID)
	}
	for i, t := range p.Tools {
		if !slices.Contains(builtin.ToolNames(), t) {
			return config.Profile{}, fmt.Errorf("tools[%d]: unknown tool %q", i, t)
		}
	}
	marks, err := e.writtenMarks(profileItems(p))
	if err != nil {
		return config.Profile{}, err
	}
	if err := config.SaveProfile(e.dataDir, p); err != nil {
		return config.Profile{}, err
	}
	if err := e.addApprovals(marks); err != nil {
		return config.Profile{}, err
	}
	e.loadProfiles()
	return e.profile(p.ID)
}

// DeleteProfile removes a profile's file. Deleting default.yaml brings back
// the built-in default. Sessions of a deleted profile fail to start until
// it exists again.
func (e *Engine) DeleteProfile(id string) error {
	if err := config.DeleteProfile(e.dataDir, id); err != nil {
		return err
	}
	e.loadProfiles()
	return nil
}

// SetProjectProfile changes the profile new sessions of a project start
// with (HRN-004).
func (e *Engine) SetProjectProfile(ctx context.Context, projectID, profileID string) error {
	p, err := e.store.GetProject(ctx, projectID)
	if err != nil {
		return err
	}
	if _, err := e.profileFor(p, profileID); err != nil {
		return err
	}
	p.DefaultProfileID = profileID
	return e.store.UpdateProject(ctx, p)
}

// expandCommand returns text with a slash command of commands written out: "/name rest"
// is the command's prompt, with the rest after it. Text that names none of them is
// returned as it is, an agent's own command among them.
func expandCommand(text string, commands []config.Command) string {
	text = strings.TrimSpace(text)
	name, args := text, ""
	if i := strings.IndexFunc(text, unicode.IsSpace); i >= 0 {
		name, args = text[:i], text[i:]
	}
	name, ok := strings.CutPrefix(name, "/")
	if !ok {
		return text
	}
	for _, c := range commands {
		if c.Name == name {
			if args = strings.TrimSpace(args); args != "" {
				return c.Prompt + "\n\n" + args
			}
			return c.Prompt
		}
	}
	return text
}

// commandsOf returns a profile's slash commands as the session advertises them, marked
// as the profile's.
func commandsOf(p config.Profile) event.AvailableCommandsData {
	data := event.AvailableCommandsData{AvailableCommands: []event.AvailableCommand{}}
	if p.Harness == "" || p.Harness == builtin.ID {
		// The built-in harness's own command (HRN-013).
		data.AvailableCommands = append(data.AvailableCommands, event.AvailableCommand{Name: builtin.CompactCommand, Description: "Summarise the conversation so far to free up context"})
	}
	for _, c := range p.Commands {
		data.AvailableCommands = append(data.AvailableCommands, event.AvailableCommand{Name: c.Name, Description: c.Description, Profile: true})
	}
	return data
}

// withAgentCommands is a session's command list: the profile's and the built-in
// harness's own, as commandsOf gives them, then those an external agent advertised in
// listed, an available_commands_update as the agent sent it or as a session's last one
// has it. A profile's command comes first and takes a name an agent's has too, since
// the engine writes it out before the agent sees the message (GUI-004). What the engine
// put into listed itself, the profile's commands marked so, is left out of the agent's.
func withAgentCommands(own event.AvailableCommandsData, listed any) event.AvailableCommandsData {
	var agent event.AvailableCommandsData
	switch b := listed.(type) {
	case []byte:
		json.Unmarshal(b, &agent)
	case json.RawMessage:
		json.Unmarshal(b, &agent)
	default:
		if b, err := json.Marshal(listed); err == nil {
			json.Unmarshal(b, &agent)
		}
	}
	out := event.AvailableCommandsData{AvailableCommands: slices.Clone(own.AvailableCommands)}
	for _, c := range agent.AvailableCommands {
		if c.Profile || slices.ContainsFunc(out.AvailableCommands, func(o event.AvailableCommand) bool { return o.Name == c.Name }) {
			continue
		}
		out.AvailableCommands = append(out.AvailableCommands, c)
	}
	return out
}

// ProfileYAML returns a profile's file as written, or the profile in YAML
// when it has no file yet (the built-in default, a preset's profile).
func (e *Engine) ProfileYAML(id string) (string, error) {
	text, err := config.ReadProfileFile(e.dataDir, id)
	if err != nil || text != "" {
		return text, err
	}
	p, err := e.profile(id)
	if err != nil {
		return "", err
	}
	b, err := yaml.Marshal(p)
	return string(b), err
}

// CheckProfileYAML reports the problems in text as a profile file; none
// means it can be saved (GUI-009).
func (e *Engine) CheckProfileYAML(id, text string) []config.Issue {
	if _, issue := config.ParseProfile(id, []byte(text), builtin.ToolNames()); issue != nil {
		return []config.Issue{*issue}
	}
	return []config.Issue{}
}

// SaveProfileYAML writes text as profiles/<id>.yaml once it is valid.
func (e *Engine) SaveProfileYAML(id, text string) error {
	var marks []string
	if p, issue := config.ParseProfile(id, []byte(text), builtin.ToolNames()); issue == nil {
		var err error
		if marks, err = e.writtenMarks(profileItems(p)); err != nil {
			return err
		}
	}
	if err := config.WriteProfileFile(e.dataDir, id, text, builtin.ToolNames()); err != nil {
		return err
	}
	if err := e.addApprovals(marks); err != nil {
		return err
	}
	e.loadProfiles()
	return nil
}
