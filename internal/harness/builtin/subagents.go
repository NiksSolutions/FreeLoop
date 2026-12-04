package builtin

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/FinanceNik/Freeloop/internal/harness"
	"github.com/FinanceNik/Freeloop/internal/permission"
	"github.com/FinanceNik/Freeloop/internal/provider"
)

// subagentChoicesWait bounds listing the providers' models for the form; each
// provider is asked for at most a few seconds, all at once.
const subagentChoicesWait = 15 * time.Second

// subagentModes are the modes the agent can propose for subagents, with what
// each lets them do, as the window's mode menu says it.
var subagentModes = []struct {
	mode        permission.Mode
	name, about string
}{
	{permission.ModeAsk, "Ask", "Asks before anything that changes files or runs a command, unless a rule decides."},
	{permission.ModeAcceptEdits, "Accept edits", "File edits in the project go ahead; commands still ask."},
	{permission.ModePlan, "Plan", "Only reads; nothing in the project changes."},
	{permission.ModeBypass, "Bypass", "Nothing asks, except protected paths and deny rules."},
}

// configureSubagents asks the user what the subagents the task tool starts run on
// and may do without asking (HRN-014): a model and a permission mode, in a form,
// which only the user answers. The model proposes both and chooses neither; the
// answer holds for the task calls after it.
func configureSubagents() *tool {
	var modes []any
	for _, m := range subagentModes {
		modes = append(modes, string(m.mode))
	}
	return &tool{
		spec: provider.ToolSpec{
			Name:        "configure_subagents",
			Description: "Ask the user which model the subagents you start with the task tool run on, and what they may do without asking (their permission mode). Call it before the task tool when the user names a model or permissions for subagents, or wants subagents to work without approving each step; otherwise subagents run on your model and ask before edits and commands. The user's answer holds for every later task call; call it again only to change it.",
			InputSchema: schema(nil, map[string]any{
				"model":  str("The model the user named for the subagents, as they wrote it, if they did."),
				"mode":   map[string]any{"type": "string", "enum": modes, "description": "The mode to propose: ask (asks before edits and commands), accept_edits (file edits go ahead, commands still ask), plan (reads only) or bypass (nothing asks)."},
				"reason": str("What the subagents will do, in a sentence, for the user."),
			}),
		},
		kind: permission.KindOther, readOnly: true,
		prepare: func(s *session, input json.RawMessage) (*call, error) {
			var in struct{ Model, Mode, Reason string }
			if err := decode(input, &in); err != nil {
				return nil, err
			}
			if s.p.Subagents == nil {
				return nil, errors.New("subagents are not available in this session")
			}
			ctx, cancel := context.WithTimeout(context.Background(), subagentChoicesWait)
			defer cancel()
			choices, err := s.p.Subagents.Choices(ctx)
			if err != nil {
				return nil, err
			}
			if len(choices.Models) == 0 {
				return nil, errors.New("no model can be chosen for subagents: no provider has a key")
			}
			f := subagentForm(choices, in.Model, permission.Mode(in.Mode), in.Reason, s.Mode() == permission.ModePlan)
			return &call{
				title:   "Choosing the subagents' model and permissions",
				options: permission.FormOptions,
				form:    &permission.Form{Server: "The agent", Message: f.message, Schema: f.schema},
				run: func(ctx context.Context, d permission.Decision) (result, error) {
					c, m, err := f.pick(d.Answers)
					if err != nil {
						return result{}, err
					}
					if err := s.p.Subagents.Choose(ctx, c); err != nil {
						return result{}, err
					}
					return result{text: fmt.Sprintf("The user chose: the subagents you start from now on run on %s in %s mode.", modelName(m), c.Mode)}, nil
				},
			}, nil
		},
	}
}

// chooser is the form for the subagents' model and mode, and how to read its answers.
type chooser struct {
	message string
	schema  json.RawMessage
	models  []harness.SubagentModel
	modes   []permission.Mode
}

// subagentForm puts the models and modes to the user, starting on what the agent
// proposed where the user has it, else on what the subagents get now. Models go by
// their place in the list, since a model's name can hold any character.
func subagentForm(c harness.SubagentChoices, model string, mode permission.Mode, reason string, planning bool) chooser {
	f := chooser{models: c.Models, modes: c.Modes}
	var msg strings.Builder
	msg.WriteString("The agent will hand work to subagents")
	if r := strings.TrimSpace(reason); r != "" {
		msg.WriteString(": " + strings.TrimSuffix(r, "."))
	}
	msg.WriteString(". Choose the model they run on and what they may do without asking you. Your choice holds for this session's subagents until the agent asks again, or Freeloop restarts.")
	at := matchModel(c.Models, model)
	if at < 0 && strings.TrimSpace(model) != "" {
		fmt.Fprintf(&msg, " It asked for %q, which is not among your models.", strings.TrimSpace(model))
	}
	if at < 0 {
		at = max(0, slices.IndexFunc(c.Models, func(m harness.SubagentModel) bool {
			return m.Provider == c.Current.Provider && m.Model == c.Current.Model
		}))
	}
	if planning {
		msg.WriteString(" While this session plans, its subagents only read.")
	}
	var models []map[string]any
	for i, m := range c.Models {
		models = append(models, map[string]any{"const": strconv.Itoa(i), "title": modelName(m)})
	}
	start := c.Current.Mode
	if mode.Valid() && slices.Contains(c.Modes, mode) {
		start = mode
	}
	if !slices.Contains(c.Modes, start) {
		start = permission.ModeAsk
	}
	var modes []map[string]any
	for _, m := range subagentModes {
		if slices.Contains(c.Modes, m.mode) {
			modes = append(modes, map[string]any{"const": string(m.mode), "title": m.name, "description": m.about})
		}
	}
	// The fields show in the order of their names: model, then permissions.
	f.schema, _ = json.Marshal(map[string]any{
		"type":     "object",
		"required": []string{"model", "permissions"},
		"properties": map[string]any{
			"model":       map[string]any{"type": "string", "title": "Model", "oneOf": models, "default": strconv.Itoa(at)},
			"permissions": map[string]any{"type": "string", "title": "Permissions", "oneOf": modes, "default": string(start)},
		},
	})
	f.message = msg.String()
	return f
}

// pick reads the user's answers.
func (f chooser) pick(answers map[string]any) (harness.SubagentChoice, harness.SubagentModel, error) {
	s, _ := answers["model"].(string)
	i, err := strconv.Atoi(s)
	if err != nil || i < 0 || i >= len(f.models) {
		return harness.SubagentChoice{}, harness.SubagentModel{}, errors.New("the answer names no model")
	}
	mode, _ := answers["permissions"].(string)
	if !slices.Contains(f.modes, permission.Mode(mode)) {
		return harness.SubagentChoice{}, harness.SubagentModel{}, errors.New("the answer names no permission mode")
	}
	m := f.models[i]
	return harness.SubagentChoice{Provider: m.Provider, Model: m.Model, Mode: permission.Mode(mode)}, m, nil
}

// matchModel finds the model the user named, as the agent passed it on: the same
// name, else the first whose name holds it, ignoring case, spaces and punctuation,
// so "Sonnet 5.5" finds claude-sonnet-5-5. -1 is none.
func matchModel(models []harness.SubagentModel, named string) int {
	want := squash(named)
	if want == "" {
		return -1
	}
	if i := slices.IndexFunc(models, func(m harness.SubagentModel) bool { return squash(m.Model) == want }); i >= 0 {
		return i
	}
	return slices.IndexFunc(models, func(m harness.SubagentModel) bool { return strings.Contains(squash(m.Model), want) })
}

func squash(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			return unicode.ToLower(r)
		}
		return -1
	}, s)
}

func modelName(m harness.SubagentModel) string {
	if m.ProviderName == "" {
		return m.Model
	}
	return m.Model + " (" + m.ProviderName + ")"
}
