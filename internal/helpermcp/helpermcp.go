// Package helpermcp is the app's own MCP server for an external agent's helper tools
// (HRN-023): start_helper, wait_helpers, send_helper and stop_helper, as the built-in
// agent has them. The agent starts it over stdio with its other servers, as the app's
// program run as helper-mcp with the headless socket and the session; each tool call
// is a helpers.* call on the socket (internal/rpc), where the engine does the work,
// asks the user before a helper starts, and lets a session steer only its own.
package helpermcp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/FinanceNik/Freeloop/internal/harness"
	"github.com/FinanceNik/Freeloop/internal/rpc"
)

// Caller makes a call on the headless socket and decodes its result into out.
type Caller func(ctx context.Context, method string, params, out any) error

// Dialer calls the socket at path, a connection per call, so a long wait holds no
// other: one the context ends is closed, which ends the call.
func Dialer(path string) Caller {
	return func(ctx context.Context, method string, params, out any) error {
		c, err := rpc.Dial(path)
		if err != nil {
			return err
		}
		done := make(chan error, 1)
		go func() { done <- c.Call(method, params, out) }()
		select {
		case err := <-done:
			c.Close()
			return err
		case <-ctx.Done():
			c.Close()
			<-done
			return ctx.Err()
		}
	}
}

// Server is the MCP server for session sid's helper tools.
func Server(ctx context.Context, call Caller, sid string) *sdk.Server {
	s := sdk.NewServer(&sdk.Implementation{Name: harness.HelperServer, Title: "FreeLoop helpers", Version: "1"}, nil)
	// The profiles a helper may be, as start_helper's description lists them; none
	// listed when the app cannot be reached now, which a call then says.
	var profiles []harness.HelperProfile
	call(ctx, "helpers.profiles", map[string]any{"session": sid}, &profiles)
	for _, t := range harness.HelperTools() {
		tool := &sdk.Tool{Name: t.Name, Description: t.Description, InputSchema: t.InputSchema}
		if t.Name == "start_helper" {
			tool.Description += harness.HelperProfilesText(profiles)
		}
		if t.Name == "wait_helpers" {
			tool.Annotations = &sdk.ToolAnnotations{ReadOnlyHint: true}
		}
		name := t.Name
		s.AddTool(tool, func(ctx context.Context, req *sdk.CallToolRequest) (*sdk.CallToolResult, error) {
			text, err := handle(ctx, call, sid, name, req.Params.Arguments)
			if err != nil {
				return &sdk.CallToolResult{IsError: true, Content: []sdk.Content{&sdk.TextContent{Text: err.Error()}}}, nil
			}
			return &sdk.CallToolResult{Content: []sdk.Content{&sdk.TextContent{Text: text}}}, nil
		})
	}
	return s
}

// handle makes a tool call's helpers.* call and words its answer as the built-in
// agent's tool would.
func handle(ctx context.Context, call Caller, sid, tool string, args json.RawMessage) (string, error) {
	var in struct {
		Description string   `json:"description"`
		Prompt      string   `json:"prompt"`
		Profile     string   `json:"profile"`
		Helper      string   `json:"helper"`
		Message     string   `json:"message"`
		Helpers     []string `json:"helpers"`
		Any         bool     `json:"any"`
		Timeout     int      `json:"timeout_seconds"`
	}
	if len(args) > 0 {
		if err := json.Unmarshal(args, &in); err != nil {
			return "", fmt.Errorf("invalid input: %v", err)
		}
	}
	need := func(fields ...string) error {
		for _, f := range fields {
			v := map[string]string{"description": in.Description, "prompt": in.Prompt, "helper": in.Helper, "message": in.Message}[f]
			if strings.TrimSpace(v) == "" {
				return fmt.Errorf("missing required field %q", f)
			}
		}
		return nil
	}
	params := map[string]any{"session": sid}
	var h harness.Helper
	switch tool {
	case "start_helper":
		if err := need("description", "prompt"); err != nil {
			return "", err
		}
		params["description"], params["prompt"], params["profile"] = in.Description, in.Prompt, in.Profile
		if err := call(ctx, "helpers.start", params, &h); err != nil {
			return "", err
		}
		return harness.HelperStartedText(h), nil
	case "wait_helpers":
		params["helpers"], params["any"], params["timeoutSeconds"] = in.Helpers, in.Any, in.Timeout
		var list []harness.Helper
		if err := call(ctx, "helpers.wait", params, &list); err != nil {
			return "", err
		}
		return harness.HelperWaitText(list), nil
	case "send_helper":
		if err := need("helper", "message"); err != nil {
			return "", err
		}
		params["helper"], params["message"] = in.Helper, in.Message
		if err := call(ctx, "helpers.send", params, &h); err != nil {
			return "", err
		}
		return harness.HelperSentText(h), nil
	case "stop_helper":
		if err := need("helper"); err != nil {
			return "", err
		}
		params["helper"] = in.Helper
		if err := call(ctx, "helpers.stop", params, &h); err != nil {
			return "", err
		}
		return harness.HelperStoppedText(h), nil
	}
	return "", fmt.Errorf("no tool %q", tool)
}

// Main runs the server over stdio for the program's arguments after helper-mcp: the
// socket and the session. It returns the program's exit code.
func Main(args []string) int {
	if len(args) != 2 || args[0] == "" || args[1] == "" {
		fmt.Fprintln(os.Stderr, "usage: helper-mcp <socket> <session>")
		return 2
	}
	ctx := context.Background()
	if err := Server(ctx, Dialer(args[0]), args[1]).Run(ctx, &sdk.StdioTransport{}); err != nil && !errors.Is(err, context.Canceled) {
		fmt.Fprintln(os.Stderr, "helper-mcp:", err)
		return 1
	}
	return 0
}
