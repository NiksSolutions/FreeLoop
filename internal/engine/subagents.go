package engine

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/FinanceNik/Freeloop/internal/config"
	"github.com/FinanceNik/Freeloop/internal/event"
	"github.com/FinanceNik/Freeloop/internal/harness"
	"github.com/FinanceNik/Freeloop/internal/permission"
	"github.com/FinanceNik/Freeloop/internal/provider"
	"github.com/FinanceNik/Freeloop/internal/session"
)

// Subagents (HRN-014): the built-in harness's task tool starts a child
// session in the parent's project, environment and folder (a worktree is
// shared), with its profile. The child runs on the parent's model and mode
// until the user chooses others for the session's subagents, through the
// configure_subagents tool's form; bypass then holds for them as it would
// in a session the user switched to it, and while the parent plans, its
// subagents only read. The child's tool calls go through the permission
// broker as its own, so their approvals show in the child session and the
// attention view; the parent waits for the child's turn and gets its final
// reply. A child gets no task tool of its own.

// sessionSubagents is a session's harness.Subagents.
type sessionSubagents struct {
	e   *Engine
	sid string
}

func (s sessionSubagents) Run(ctx context.Context, description, prompt string) (harness.SubagentResult, error) {
	e := s.e
	parent, err := e.store.GetSession(ctx, s.sid)
	if err != nil {
		return harness.SubagentResult{}, err
	}
	next, chosen := e.nextSubagent(parent)
	if permission.Mode(parent.Mode) == permission.ModePlan {
		next.Mode = permission.ModePlan
	}
	req := CreateSessionRequest{
		Title: "Subagent: " + strings.TrimSpace(description), ProjectRoot: parent.ProjectRoot, EnvironmentID: parent.EnvironmentID,
		ProfileID: parent.ProfileID, ProviderID: next.Provider, Model: next.Model, Mode: string(next.Mode), chosenMode: chosen,
		parent: parent.ID, optimizer: cmp.Or(parent.Optimizer, config.OptimizerOff),
	}
	if parent.Worktree != "" {
		req.shareWorktree = &parent
	}
	child, err := e.CreateSession(ctx, req)
	if err != nil {
		return harness.SubagentResult{}, err
	}
	// The model wrote this text, so its @ words attach nothing.
	if _, err := e.enqueue(ctx, child.ID, queued{text: prompt, noMentions: true}); err != nil {
		return harness.SubagentResult{SessionID: child.ID}, err
	}
	// The child's runtime, and a container it started, stop until the
	// user prompts it again, also when the parent's turn was stopped.
	defer e.stopRuntime(child.ID)
	e.mu.Lock()
	r := e.runtimes[child.ID]
	e.mu.Unlock()
	if r != nil {
		r.mu.Lock()
		done := r.done
		r.mu.Unlock()
		if done != nil {
			select {
			case <-done:
			case <-ctx.Done():
				// The parent's turn was stopped: so is the child's.
				e.stopTurn(child.ID, "Stopped with the turn that started it.")
				<-done
				return harness.SubagentResult{SessionID: child.ID}, ctx.Err()
			}
		}
	}
	events, err := e.store.Events(ctx, child.ID, 0)
	if err != nil {
		return harness.SubagentResult{SessionID: child.ID}, err
	}
	// Its mode as it ended: bypass that no longer holds started it asking.
	if c, err := e.store.GetSession(ctx, child.ID); err == nil {
		child = c
	}
	return harness.SubagentResult{SessionID: child.ID, Text: lastReply(events), Model: child.Model, Mode: permission.Mode(child.Mode)}, nil
}

// Choices are the models of every provider that can be called unasked, the
// session's own first, and every mode but auto, which the built-in agent
// does not have; bypass only where it holds now.
func (s sessionSubagents) Choices(ctx context.Context) (harness.SubagentChoices, error) {
	e := s.e
	parent, err := e.store.GetSession(ctx, s.sid)
	if err != nil {
		return harness.SubagentChoices{}, err
	}
	out := harness.SubagentChoices{Modes: []permission.Mode{permission.ModeAsk, permission.ModeAcceptEdits, permission.ModePlan}}
	if e.bypassRefusal(parent.ProjectID) == nil {
		out.Modes = append(out.Modes, permission.ModeBypass)
	}
	out.Current, _ = e.nextSubagent(parent)
	for _, o := range e.modelOptions(ctx, parent, true) {
		if o.ID != optionModelID {
			continue
		}
		for _, c := range o.Choices {
			if providerID, model, ok := strings.Cut(c.Value, modelSeparator); ok && providerID != "" && model != "" {
				out.Models = append(out.Models, harness.SubagentModel{Provider: providerID, ProviderName: c.Group, Model: model})
			}
		}
	}
	return out, nil
}

// Choose keeps the user's choice for the session's subagents while the app
// runs; after a restart they run on the session's own model and mode again
// until the user chooses anew.
func (s sessionSubagents) Choose(ctx context.Context, c harness.SubagentChoice) error {
	e := s.e
	parent, err := e.store.GetSession(ctx, s.sid)
	if err != nil {
		return err
	}
	if !c.Mode.Valid() || c.Mode == permission.ModeAuto {
		return fmt.Errorf("subagents cannot run in %s mode", c.Mode)
	}
	if c.Mode == permission.ModeBypass {
		if err := e.bypassRefusal(parent.ProjectID); err != nil {
			return err
		}
	}
	if _, err := e.provider(c.Provider); err != nil {
		return err
	}
	if err := e.requireTools(ctx, c.Provider, c.Model); err != nil {
		return err
	}
	e.mu.Lock()
	if e.subagentChoices == nil {
		e.subagentChoices = map[string]harness.SubagentChoice{}
	}
	e.subagentChoices[s.sid] = c
	e.mu.Unlock()
	return nil
}

// nextSubagent is what session parent's next subagent runs on and may do:
// the user's choice, and chosen, else the parent's own model and mode, an
// unattended mode asking instead, as in any session the user did not
// switch to it.
func (e *Engine) nextSubagent(parent session.Session) (c harness.SubagentChoice, chosen bool) {
	e.mu.Lock()
	c, chosen = e.subagentChoices[parent.ID]
	e.mu.Unlock()
	if !chosen {
		c = harness.SubagentChoice{Provider: parent.ProviderID, Model: parent.Model, Mode: permission.Mode(parent.Mode)}
		if !c.Mode.Valid() || c.Mode.Unattended() {
			c.Mode = permission.ModeAsk
		}
	}
	return c, chosen
}

// subagentsOf lists the sessions session sid's task tool started.
func (e *Engine) subagentsOf(ctx context.Context, sid string) []session.Session {
	list, err := e.store.ListSessions(ctx)
	if err != nil {
		return nil
	}
	var out []session.Session
	for _, s := range list {
		if s.ParentID == sid {
			out = append(out, s)
		}
	}
	return out
}

// lastReply is the subagent's final answer: the text of the last message
// in its context (the built-in harness records it as history_message),
// else the agent text streamed after the last user message or tool call.
func lastReply(events []event.Event) string {
	var history string
	var streamed strings.Builder
	for _, ev := range events {
		switch ev.Type {
		case event.HistoryMessage:
			var h struct {
				Message provider.Message `json:"message"`
			}
			if json.Unmarshal(ev.Data, &h) == nil && h.Message.Role == provider.RoleAssistant {
				var sb strings.Builder
				for _, p := range h.Message.Parts {
					if p.Type == provider.PartText {
						sb.WriteString(p.Text)
					}
				}
				history = sb.String()
			}
		case event.UserMessageChunk, event.ToolCall:
			streamed.Reset()
		case event.AgentMessageChunk:
			var c event.MessageChunk
			if json.Unmarshal(ev.Data, &c) == nil {
				streamed.WriteString(c.Content.Text)
			}
		}
	}
	if strings.TrimSpace(history) != "" {
		return strings.TrimSpace(history)
	}
	return strings.TrimSpace(streamed.String())
}
