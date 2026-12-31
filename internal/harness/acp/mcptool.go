package acp

import (
	"encoding/json"
	"regexp"
	"strings"

	sdk "github.com/coder/acp-go-sdk"

	"github.com/FinanceNik/Freeloop/internal/harness"
)

// Which tool a call uses, for the deny rules and guard hooks that name one (SEC-002,
// EXT-005). ACP gives a call a kind and a title, for people; which MCP server's tool it is
// each agent says in its own way, or not at all. TestPresetsNameTheirMCPTools holds the
// pinned versions to it:
//
//   - Claude Code marks each call _meta.claudeCode.toolName, mcp__github__create_issue.
//   - goose marks each call _meta.goose.toolCall: toolName github__create_issue of the
//     extension extensionName, github (goose.go).
//   - Codex marks an MCP tool's call is_mcp_tool_call, with server and tool in its input,
//     and its question about one is_mcp_tool_approval.
//   - OpenCode titles the call github_create_issue (HarnessPreset.MCPTitle).
//   - Copilot CLI and Gemini CLI ask about create_issue and do not say whose it is.
//     Copilot CLI titles the call github-create_issue, but puts there what the model
//     wrote as a description, if it wrote one, so that title says nothing.
//
// The protocol has a field for the tool's name since September 2026, which is not read yet.

// calledTool is the tool a call uses, as far as its agent says.
type calledTool struct {
	// mcp is an MCP server's tool, by the app's name for it (harness.MCPToolName); empty
	// for a tool of the agent's own.
	mcp string
	// said is false while the agent has said neither.
	said bool
	// claude is the name of a tool of Claude Code's own.
	claude string
	// goose is the tool of goose's own it is, which says what the call does, and title is
	// what goose's question about it begins with (goose.go).
	goose gooseTool
	title string
}

// callOf reads the _meta and the input of the call a question is about.
func callOf(c sdk.ToolCallUpdate) (meta map[string]any, input any) {
	kept, _ := c.Meta.Value()
	meta = make(map[string]any, len(kept))
	for key, raw := range kept {
		var v any
		json.Unmarshal(raw, &v)
		meta[key] = v
	}
	if raw, ok := c.RawInput.Value(); ok {
		json.Unmarshal(raw, &input)
	}
	return meta, input
}

// markedTool reads the mark an agent's adapter puts on a call: what the agent writes, not
// its model.
func markedTool(meta map[string]any, input any) calledTool {
	if mark, ok := meta["claudeCode"].(map[string]any); ok {
		if name, _ := mark["toolName"].(string); name != "" {
			if rest, ok := strings.CutPrefix(name, "mcp__"); ok {
				// Joined again, so that a long one is shortened as the app's own is.
				server, tool, _ := strings.Cut(rest, "__")
				return calledTool{mcp: harness.MCPToolName(server, tool), said: true}
			}
			return calledTool{said: true, claude: name}
		}
	}
	if mark, ok := meta["goose"].(map[string]any); ok {
		call, _ := mark["toolCall"].(map[string]any)
		name, _ := call["toolName"].(string)
		extension, _ := call["extensionName"].(string)
		inference, _ := mark["inference"].(map[string]any)
		provider, _ := inference["provider"].(string)
		return gooseCall(name, extension, provider)
	}
	if mcp, _ := meta["is_mcp_tool_call"].(bool); mcp {
		in, _ := input.(map[string]any)
		server, _ := in["server"].(string)
		tool, _ := in["tool"].(string)
		if server != "" && tool != "" {
			return calledTool{mcp: harness.MCPToolName(server, tool), said: true}
		}
	}
	return calledTool{}
}

// oneWord is a tool's name with nothing joined in it.
var oneWord = regexp.MustCompile(`^[A-Za-z0-9]+$`)

// titledTool reads the tool from the title a call was first given, by an agent that joins
// the server's name and the tool's there. Where the one ends and the other begins is known
// for the servers the session was given; a title that could be two servers' says neither. A
// title of one word has nothing joined in it, so it is a tool of the agent's own.
func titledTool(title, join string, servers []harness.MCPServerSpec) calledTool {
	if title == "" || join == "" {
		return calledTool{}
	}
	var found []string
	for _, m := range servers {
		if tool, ok := strings.CutPrefix(title, m.Name+join); ok && tool != "" {
			found = append(found, harness.MCPToolName(m.Name, tool))
		}
	}
	switch len(found) {
	case 0:
		return calledTool{said: oneWord.MatchString(title)}
	case 1:
		return calledTool{mcp: found[0], said: true}
	}
	return calledTool{}
}
