package harness

import (
	"cmp"
	"fmt"
	"strings"
	"time"

	"github.com/FinanceNik/Freeloop/internal/provider"
)

// The helper tools (HRN-023), as the built-in agent offers them and the app's own MCP
// server gives an external agent: one set of names, descriptions, inputs and answers.

// Waits for helpers: what one takes when the agent names no time, and the most.
const (
	HelperWait    = 10 * time.Minute
	HelperWaitMax = 30 * time.Minute
)

// HelperWaitFor is how long a wait asked for seconds takes at most.
func HelperWaitFor(seconds int) time.Duration {
	if seconds <= 0 {
		return HelperWait
	}
	return min(time.Duration(seconds)*time.Second, HelperWaitMax)
}

// Schema is the JSON schema of a tool's input, and Str a text field of one.
func Schema(required []string, props map[string]any) map[string]any {
	// Never null: Azure and OpenAI refuse the whole request over it, where Anthropic lets it pass.
	if required == nil {
		required = []string{}
	}
	return map[string]any{"type": "object", "properties": props, "required": required}
}

func Str(desc string) map[string]any { return map[string]any{"type": "string", "description": desc} }

// HelperTools are the helper tools, start first.
func HelperTools() []provider.ToolSpec {
	return []provider.ToolSpec{
		{
			Name:        "start_helper",
			Description: "Start a helper: another agent that works on a self-contained task in the same project folder while you go on. It returns at once with the helper's ID; call wait_helpers for its answer. Start several for independent tasks, such as surveying separate parts of a codebase, and give helpers that change files separate files, since they share the folder. A helper cannot see this conversation: put everything it needs in the prompt. Without a profile it is your own agent on your model, unless the user chose otherwise; a profile makes it another agent or model, such as a cheaper one for a search. It is never in a looser permission mode than you, and the user may be asked before it starts.",
			InputSchema: Schema([]string{"description", "prompt"}, map[string]any{
				"description": Str("A short name for the helper's task, three to six words."),
				"prompt":      Str("The full instructions for the helper, with every detail it needs."),
				"profile":     Str("The profile the helper runs on, from the list in this tool's description; your own when left out."),
			}),
		},
		{
			Name:        "wait_helpers",
			Description: "Wait for helpers you started and get their answers. With no helpers named it waits for all of yours. It returns when every one has settled (done, failed, stopped, or waiting for the user to answer it), or with any set, as soon as one has that you were not yet told of. At the timeout it returns with who is still working: call it again to go on waiting. A helper that settles while you are not waiting is reported to you in a message of its own.",
			InputSchema: Schema(nil, map[string]any{
				"helpers":         map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "The IDs of the helpers to wait for; all of yours when left out."},
				"any":             map[string]any{"type": "boolean", "description": "Return as soon as one helper has settled, not when all have."},
				"timeout_seconds": map[string]any{"type": "integer", "description": "How long to wait at most; 600 when left out, 1800 at most."},
			}),
		},
		{
			Name:        "send_helper",
			Description: "Send one of your helpers another message: a follow-up question, a correction or the next step. The helper keeps what it did and said before. If it is still working, it takes the message when its current turn ends. Call wait_helpers for its answer.",
			InputSchema: Schema([]string{"helper", "message"}, map[string]any{
				"helper":  Str("The helper's ID, as start_helper returned it."),
				"message": Str("What to tell the helper."),
			}),
		},
		{
			Name:        "stop_helper",
			Description: "Stop one of your helpers: its current turn, and messages you sent it that it has not taken yet. It stays, with what it did so far, and send_helper gives it work again.",
			InputSchema: Schema([]string{"helper"}, map[string]any{
				"helper": Str("The helper's ID, as start_helper returned it."),
			}),
		},
	}
}

// HelperProfilesText lists the profiles a helper may be, for start_helper's
// description: the session's own first.
func HelperProfilesText(profiles []HelperProfile) string {
	if len(profiles) == 0 {
		return ""
	}
	var sb strings.Builder
	sb.WriteString("\n\nProfiles a helper may be (the first is your own):")
	for _, p := range profiles {
		fmt.Fprintf(&sb, "\n- %s: %s, %s", p.ID, cmp.Or(p.Name, p.ID), p.Agent)
		if p.Model != "" {
			fmt.Fprintf(&sb, " on %s", p.Model)
		}
		if d := strings.TrimSpace(p.Description); d != "" {
			sb.WriteString(". " + d)
		}
	}
	return sb.String()
}

// HelperStartedText is start_helper's answer.
func HelperStartedText(h Helper) string {
	model := h.Model
	if model == "" {
		model = "its agent's own model"
	}
	return fmt.Sprintf("Helper %s started: %s. It works in the background on %s in %s mode; call wait_helpers for its answer.", h.SessionID, h.Name, model, h.Mode)
}

// HelperSentText is send_helper's answer.
func HelperSentText(h Helper) string {
	return fmt.Sprintf("Sent to helper %s (%s); it works on it. Call wait_helpers for its answer.", h.SessionID, h.Name)
}

// HelperStoppedText is stop_helper's answer.
func HelperStoppedText(h Helper) string {
	if h.Settled() && h.State != HelperStopped && h.State != HelperWaiting {
		return fmt.Sprintf("Helper %s (%s) was not working: it is %s.", h.SessionID, h.Name, h.State)
	}
	return fmt.Sprintf("Helper %s (%s) is stopped.", h.SessionID, h.Name)
}

// HelperWaitText is wait_helpers' answer: each helper with its state and answer.
func HelperWaitText(list []Helper) string {
	if len(list) == 0 {
		return "You have no helpers. Start one with start_helper."
	}
	var sb strings.Builder
	for _, h := range list {
		answer := strings.TrimSpace(h.Text)
		switch {
		case !h.Settled():
			answer = "Still working."
		case h.State == HelperWaiting:
			answer = "Waiting for the user to answer it; it goes on when they have." + soFar(answer)
		case answer == "":
			answer = "It gave no answer."
		}
		fmt.Fprintf(&sb, "<helper id=%q name=%q state=%q>\n%s\n</helper>\n", h.SessionID, h.Name, h.State, answer)
	}
	return strings.TrimSpace(sb.String())
}

// soFar is an answer that follows a sentence, when there is one.
func soFar(text string) string {
	if text == "" {
		return ""
	}
	return " So far: " + text
}
