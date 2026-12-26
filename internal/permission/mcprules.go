package permission

import (
	"path"
	"slices"
	"strings"
)

// mcpPrefix starts every MCP tool's name: mcp__<server>__<tool> (MCP-003).
const mcpPrefix = "mcp__"

// Names are what a deny rule or a guard hook may know the call by, the most exact
// first: an external agent's MCP tool, then the call's own tool. An allow rule goes by
// the last alone (OQ-069).
func (r Request) Names() []string {
	if r.MCPTool != "" {
		return []string{r.MCPTool, r.Tool}
	}
	return []string{r.Tool}
}

// deniesSomeMCPTool reports a deny rule that may name an MCP tool, whichever it is. One on
// a command or a path does not: an MCP tool's call names neither.
func deniesSomeMCPTool(r Rule) bool {
	if r.Effect != Deny || r.Command != "" || r.Path != "" {
		return false
	}
	start := r.Tool
	if i := strings.IndexAny(start, `*?[\`); i >= 0 {
		// A pattern may go on as an MCP tool's name does, whatever it starts with.
		start = start[:min(i, len(mcpPrefix))]
		return strings.HasPrefix(mcpPrefix, start)
	}
	return strings.HasPrefix(start, mcpPrefix)
}

// ClosesMCPServer reports whether rules deny every tool of an MCP server, by a rule for
// mcp__<server>__* or a wider one. An external agent is then not given the server
// (MCP-004): some run a tool without asking, which no rule reaches.
func ClosesMCPServer(rules []Rule, server string) bool {
	return slices.ContainsFunc(rules, func(r Rule) bool {
		if r.Effect != Deny || r.Command != "" || r.Path != "" || !strings.HasSuffix(r.Tool, "*") {
			return false
		}
		// Its last * matches nothing here, and so whatever follows.
		all, _ := path.Match(r.Tool, mcpPrefix+server+"__")
		return all
	})
}
