// Package provider defines the model endpoint interface and the
// provider-neutral conversation types the built-in harness keeps its history
// in. Adapters live in subpackages; normalization (tool-call IDs, buffered
// tool arguments, reasoning fields) happens inside each adapter so the
// harness only ever sees these types (PRV-004).
package provider

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
)

// Type is a provider implementation.
type Type string

const (
	TypeAnthropic Type = "anthropic"
	// TypeScripted plays a fixed demo script; development builds only.
	TypeScripted Type = "scripted"
)

// Provider is one configured model endpoint.
type Provider interface {
	ID() string
	ListModels(ctx context.Context) ([]ModelInfo, error)
	Capabilities(model string) ModelCaps
	// Stream sends a request and returns its events. The channel ends with
	// exactly one event of type EventDone or EventError.
	Stream(ctx context.Context, req ChatRequest) (<-chan Event, error)
}

// ModelInfo describes a model a provider offers.
type ModelInfo struct {
	ID          string `json:"id"`
	DisplayName string `json:"displayName"`
}

// CapsSource says where a model's capabilities came from.
type CapsSource string

const (
	// CapsStatic: the adapter knows the model family.
	CapsStatic CapsSource = "static"
	// CapsReported: the endpoint described the model (Ollama /api/show).
	CapsReported CapsSource = "reported"
	// CapsProbe: a tool-calling probe ran against the model.
	CapsProbe CapsSource = "probe"
	// CapsOverride: the user set them.
	CapsOverride CapsSource = "override"
	// CapsUnknown: nothing is known yet; Tools is false until a probe runs.
	CapsUnknown CapsSource = "unknown"
)

// ModelCaps is what the built-in harness may rely on for a model (PRV-005).
type ModelCaps struct {
	Source            CapsSource `json:"source"`
	Tools             bool       `json:"tools"`
	ParallelTools     bool       `json:"parallelTools"`
	StreamedToolArgs  bool       `json:"streamedToolArgs"`
	StableToolCallIDs bool       `json:"stableToolCallIds"`
	Reasoning         bool       `json:"reasoning"`
	// Effort reports support for the effort levels low through max.
	Effort        bool `json:"effort"`
	PromptCaching bool `json:"promptCaching"`
	// Images reports that the model reads images in user messages.
	Images        bool `json:"images"`
	ContextWindow int  `json:"contextWindow"`
	// ContextLimitSet says ContextWindow is the user's own, not a detected one.
	ContextLimitSet bool `json:"contextLimitSet"`
	MaxOutput       int  `json:"maxOutput"`
}

// Role of a message.
type Role string

const (
	RoleUser      Role = "user"
	RoleAssistant Role = "assistant"
)

// PartType names a message part.
type PartType string

const (
	PartText       PartType = "text"
	PartThinking   PartType = "thinking"
	PartToolUse    PartType = "tool_use"
	PartToolResult PartType = "tool_result"
	// PartImage is a picture in a user message (SES-015).
	PartImage PartType = "image"
)

// Part is one block of a message. Fields are used per type.
type Part struct {
	Type PartType `json:"type"`
	// Text for text, thinking and tool_result parts.
	Text string `json:"text,omitempty"`
	// Opaque carries provider data that must be sent back unchanged with the
	// same provider, such as a thinking block's signature or redacted
	// thinking. Other providers drop parts they cannot read.
	Opaque   json.RawMessage `json:"opaque,omitempty"`
	Provider Type            `json:"provider,omitempty"`
	// ToolCallID links tool_use and tool_result.
	ToolCallID string          `json:"toolCallId,omitempty"`
	ToolName   string          `json:"toolName,omitempty"`
	Input      json.RawMessage `json:"input,omitempty"`
	IsError    bool            `json:"isError,omitempty"`
	// Image is an image part's picture.
	Image *Image `json:"image,omitempty"`
}

// Image is a picture attached to a user message (SES-015). History keeps
// its attachment name and type; the harness loads Data before a request,
// and Data never goes into a transcript. An adapter leaves out an image
// without data.
type Image struct {
	Name      string `json:"name"`
	MediaType string `json:"mediaType"`
	Data      []byte `json:"-"`
}

// Base64 returns the image's data in standard base64.
func (i *Image) Base64() string { return base64.StdEncoding.EncodeToString(i.Data) }

// DataURL returns the image as a data: URL.
func (i *Image) DataURL() string { return "data:" + i.MediaType + ";base64," + i.Base64() }

// Images returns the image parts of m that carry data.
func (m Message) Images() []*Image {
	var out []*Image
	for _, p := range m.Parts {
		if p.Type == PartImage && p.Image != nil && len(p.Image.Data) > 0 {
			out = append(out, p.Image)
		}
	}
	return out
}

// Message is one turn of the conversation.
type Message struct {
	Role  Role   `json:"role"`
	Parts []Part `json:"parts"`
}

// ToolCalls returns the tool_use parts of m.
func (m Message) ToolCalls() []Part {
	var out []Part
	for _, p := range m.Parts {
		if p.Type == PartToolUse {
			out = append(out, p)
		}
	}
	return out
}

// Text is the text of m's text parts, joined.
func (m Message) Text() string {
	var sb strings.Builder
	for _, p := range m.Parts {
		if p.Type == PartText {
			sb.WriteString(p.Text)
		}
	}
	return sb.String()
}

// ToolSpec is a tool offered to the model.
type ToolSpec struct {
	Name        string         `json:"name"`
	Description string         `json:"description"`
	InputSchema map[string]any `json:"inputSchema"`
}

// ChatRequest is one model call.
type ChatRequest struct {
	Model    string
	System   string
	Messages []Message
	Tools    []ToolSpec
	// NoToolCalls keeps the model from calling the tools, where the API can say
	// so (Anthropic, OpenAI's Responses, Gemini; the others ignore it). The tools
	// still go with the request, as an API may require when the history holds
	// tool calls: compaction's summary request.
	NoToolCalls bool
	MaxTokens   int
	// Effort is low, medium, high, xhigh or max; ignored when unsupported.
	Effort string
}

// UpToHigh maps the app's efforts (low to max) onto the low, medium and high every
// reasoning model of OpenAI's and those behind compatible endpoints take.
func UpToHigh(effort string) string {
	switch effort {
	case "low", "medium", "high":
		return effort
	case "xhigh", "max":
		return "high"
	}
	return ""
}

// StopReason says why a response ended.
type StopReason string

const (
	StopEndTurn   StopReason = "end_turn"
	StopToolUse   StopReason = "tool_use"
	StopMaxTokens StopReason = "max_tokens"
	StopRefusal   StopReason = "refusal"
)

// Usage is token accounting for one call (PRV-007).
type Usage struct {
	InputTokens      int64 `json:"inputTokens"`
	OutputTokens     int64 `json:"outputTokens"`
	CacheReadTokens  int64 `json:"cacheReadTokens"`
	CacheWriteTokens int64 `json:"cacheWriteTokens"`
}

// EventType names a stream event.
type EventType string

const (
	EventTextDelta     EventType = "text_delta"
	EventThinkingDelta EventType = "thinking_delta"
	// EventUsage reports the tokens spent so far, as running totals that replace an
	// earlier report; a provider that knows them before the end sends it, so a call
	// cut off still has its tokens (PRV-008). EventDone's Usage is the final count.
	EventUsage EventType = "usage"
	EventDone  EventType = "done"
	EventError EventType = "error"
)

// Event is one streamed item.
type Event struct {
	Type EventType
	Text string
	// Set on EventDone. Tool calls come only here, complete.
	Message    *Message
	StopReason StopReason
	// Usage is the final count on EventDone and the running total on EventUsage.
	Usage Usage
	// Set on EventError.
	Err error
}

// Reply makes one call and reads it to its end: the EventDone, or why there is none, with
// the tokens spent by then in Usage either way (PRV-008). on, unless nil, gets the deltas.
func Reply(ctx context.Context, p Provider, req ChatRequest, on func(Event)) (Event, error) {
	var spent Usage
	ch, err := p.Stream(ctx, req)
	if err != nil {
		return Event{}, err
	}
	for ev := range ch {
		switch ev.Type {
		case EventUsage:
			spent = ev.Usage
		case EventDone:
			return ev, nil
		case EventError:
			return Event{Usage: spent}, ev.Err
		case EventTextDelta, EventThinkingDelta:
			if on != nil {
				on(ev)
			}
		}
	}
	if err := ctx.Err(); err != nil {
		return Event{Usage: spent}, err
	}
	return Event{Usage: spent}, errors.New("the provider stream ended without a response")
}

// CallIDs makes up IDs for the tool calls a model returns without one (PRV-006). The
// history keeps them, so they must not repeat in a session: a counter alone starts
// again with the app, and after a restart an ID would be one already there, which
// pairs a result with the wrong call and which a provider switched to may refuse.
// So each carries a random part, drawn once per provider. The zero value is ready.
type CallIDs struct {
	once  sync.Once
	salt  string
	turns atomic.Int64
}

// Response returns the start of the IDs for one response's calls: the response's
// n-th call is it followed by n. A response's IDs are made from one start, so they
// stay the same for as long as the loop matches its results to its calls.
func (c *CallIDs) Response() string {
	c.once.Do(func() {
		b := make([]byte, 6)
		rand.Read(b)
		c.salt = hex.EncodeToString(b)
	})
	return c.salt + "_" + strconv.FormatInt(c.turns.Add(1), 10) + "_"
}
