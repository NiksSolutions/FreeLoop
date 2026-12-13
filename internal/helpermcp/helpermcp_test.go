package helpermcp

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/FinanceNik/Freeloop/internal/harness"
)

// HRN-023: the server offers the four helper tools, start_helper listing the profiles
// the socket gave; each call is the socket's helpers.* call for the session, worded
// as the built-in agent's tool answers; a missing field and the socket's refusal come
// back as the tool's error.
func TestTheHelperServer(t *testing.T) {
	ctx := context.Background()
	var mu sync.Mutex
	var calls []string
	call := func(_ context.Context, method string, params, out any) error {
		mu.Lock()
		p := params.(map[string]any)
		calls = append(calls, method+" "+p["session"].(string))
		mu.Unlock()
		switch method {
		case "helpers.profiles":
			*out.(*[]harness.HelperProfile) = []harness.HelperProfile{{ID: "default", Name: "Default", Agent: "the built-in agent", Model: "m"}, {ID: "cheap", Name: "Cheap", Agent: "the built-in agent", Model: "tiny"}}
		case "helpers.start":
			if p["profile"] == "nobody" {
				return errors.New(`no profile "nobody" for a helper`)
			}
			*out.(*harness.Helper) = harness.Helper{SessionID: "ses_h", Name: p["description"].(string), State: harness.HelperWorking, Model: "tiny", Mode: "ask"}
		case "helpers.wait":
			*out.(*[]harness.Helper) = []harness.Helper{{SessionID: "ses_h", Name: "Search", State: harness.HelperDone, Text: "Found it."}}
		}
		return nil
	}
	st, ct := sdk.NewInMemoryTransports()
	go Server(ctx, call, "ses_p").Run(ctx, st)
	cs, err := sdk.NewClient(&sdk.Implementation{Name: "test", Version: "1"}, nil).Connect(ctx, ct, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer cs.Close()
	tools, err := cs.ListTools(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, tl := range tools.Tools {
		names = append(names, tl.Name)
		if tl.Name == "start_helper" && (!strings.Contains(tl.Description, "- cheap: Cheap") || !strings.Contains(tl.Description, "on tiny")) {
			t.Errorf("start_helper says: %s", tl.Description)
		}
	}
	if strings.Join(names, " ") != "send_helper start_helper stop_helper wait_helpers" {
		t.Errorf("tools = %q", names)
	}
	text := func(name string, args map[string]any) (string, bool) {
		t.Helper()
		res, err := cs.CallTool(ctx, &sdk.CallToolParams{Name: name, Arguments: args})
		if err != nil {
			t.Fatal(err)
		}
		return res.Content[0].(*sdk.TextContent).Text, res.IsError
	}
	if got, bad := text("start_helper", map[string]any{"description": "Search", "prompt": "Find it.", "profile": "cheap"}); bad || !strings.HasPrefix(got, "Helper ses_h started: Search") {
		t.Errorf("start: %q", got)
	}
	if got, bad := text("wait_helpers", map[string]any{"helpers": []string{"ses_h"}}); bad || !strings.Contains(got, `state="done"`) || !strings.Contains(got, "Found it.") {
		t.Errorf("wait: %q", got)
	}
	if got, bad := text("start_helper", map[string]any{"description": "X"}); !bad || !strings.Contains(got, `"prompt"`) {
		t.Errorf("a missing prompt: %q, %v", got, bad)
	}
	if got, bad := text("start_helper", map[string]any{"description": "X", "prompt": "Y", "profile": "nobody"}); !bad || !strings.Contains(got, "nobody") {
		t.Errorf("a refused start: %q, %v", got, bad)
	}
	mu.Lock()
	defer mu.Unlock()
	for _, c := range calls {
		if !strings.HasSuffix(c, " ses_p") {
			t.Errorf("a call not for the session: %s", c)
		}
	}
}
