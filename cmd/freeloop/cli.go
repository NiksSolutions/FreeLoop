package main

import (
	"cmp"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"path/filepath"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/FinanceNik/Freeloop/internal/config"
	"github.com/FinanceNik/Freeloop/internal/engine"
	"github.com/FinanceNik/Freeloop/internal/event"
	"github.com/FinanceNik/Freeloop/internal/permission"
	"github.com/FinanceNik/Freeloop/internal/rpc"
	"github.com/FinanceNik/Freeloop/internal/session"
)

// The command line (EXT-004) is a client of the running app's headless
// API: what it starts shows in the app at once, and approvals stay with
// the app's permission broker.

var commands = []string{"sessions", "new", "import", "prompt", "events", "approvals", "approve", "deny", "optimizer", "check", "help"}

func isCommand(arg string) bool { return slices.Contains(commands, arg) }

const usage = `freeloop <command> [arguments]

  sessions                       list sessions
  new <folder> [-title t] [-profile p] [-provider id] [-model m] [-mode m] [-environment e] [-optimizer o]
                                 start a session in a project folder; prints its ID
  import -profile p [folder] [id] list an external agent's own sessions, or import one into a new session
  prompt <session> <text…>       send a message and print the reply as it comes
  events <session> [-after n]    print a session's events as JSON lines
  approvals                      list requests waiting for a decision
  approve <request> [option]     allow a request (allow_once unless an option is given)
  deny <request>                 deny a request
  optimizer <session> [id|off]   list a session's token optimizers, or switch to one
  check [-session id | -project folder] [-profile p] [-environment e] [-mode m] [-json] <tool> <command|path>
                                 say whether a call would be allowed, asked about or denied, and why;
                                 tool is shell, edit, read, search, fetch or a tool's name. Exits 0 when
                                 allowed, 2 when you would be asked, 3 when denied, 1 on an error

The app must be running; the command line talks to it.
`

func runCLI(sock string, args []string, out, errOut io.Writer) int {
	if args[0] == "help" {
		fmt.Fprint(out, usage)
		return 0
	}
	c, err := rpc.Dial(sock)
	if err != nil {
		fmt.Fprintln(errOut, err)
		return 1
	}
	defer c.Close()
	if args[0] == "check" {
		code, err := check(c, args[1:], plainWriter{out})
		if err != nil {
			fmt.Fprintln(plainWriter{errOut}, err)
			return 1
		}
		return code
	}
	if err := command(c, args, plainWriter{out}); err != nil {
		fmt.Fprintln(plainWriter{errOut}, err)
		return 1
	}
	return 0
}

// plainWriter drops control characters from what goes to the terminal.
// Titles and replies come from the model, and a shell call's title is its
// command: escape sequences in one could hide the real command at an approval.
type plainWriter struct{ w io.Writer }

func (p plainWriter) Write(b []byte) (int, error) {
	_, err := io.WriteString(p.w, plainText(string(b)))
	return len(b), err
}

func plainText(s string) string {
	return strings.Map(func(r rune) rune {
		// Format characters too: bidi overrides reorder what is shown, and
		// zero-width ones hide what a line says.
		if r != '\n' && r != '\t' && (unicode.IsControl(r) || unicode.Is(unicode.Cf, r)) {
			return -1
		}
		return r
	}, s)
}

// oneLine keeps a title on its line, so one cannot fake the rows after it.
func oneLine(s string) string {
	return strings.Join(strings.Fields(strings.NewReplacer("\r\n", " ⏎ ", "\n", " ⏎ ", "\r", " ⏎ ").Replace(s)), " ")
}

// asks is a request's line when a subagent the agent started by itself makes it (HRN-025).
func asks(subagent, title string) string {
	return fmt.Sprintf("subagent %q: %s", oneLine(subagent), title)
}

func marker(on bool) string {
	if on {
		return "*"
	}
	return " "
}

func command(c *rpc.Client, args []string, out io.Writer) error {
	switch args[0] {
	case "sessions":
		var list []session.Session
		if err := c.Call("sessions.list", nil, &list); err != nil {
			return err
		}
		for _, s := range list {
			if s.ParentID != "" {
				continue
			}
			fmt.Fprintf(out, "%s  %-18s %s  (%s)\n", s.ID, s.Status, oneLine(s.Title), filepath.Base(s.ProjectRoot))
		}
		return nil
	case "new":
		fs := flag.NewFlagSet("new", flag.ContinueOnError)
		title := fs.String("title", "", "the session's title")
		profile := fs.String("profile", "", "the profile to start with")
		mode := fs.String("mode", "", "ask, accept_edits or plan")
		prov := fs.String("provider", "", "the provider's ID (the Settings default when empty)")
		model := fs.String("model", "", "the model")
		environmentID := fs.String("environment", "", "the environment's ID, such as sandboxed")
		optimizer := fs.String("optimizer", "", "a token optimizer's ID, or off (the profile's, then the Settings default when empty)")
		if len(args) < 2 {
			return fmt.Errorf("usage: freeloop new <folder> [-title t] [-profile p] [-mode m]")
		}
		if err := fs.Parse(args[2:]); err != nil {
			return err
		}
		root, err := filepath.Abs(args[1])
		if err != nil {
			return err
		}
		var s session.Session
		if err := c.Call("sessions.create", engine.CreateSessionRequest{Title: *title, ProjectRoot: root, ProfileID: *profile, Mode: *mode, ProviderID: *prov, Model: *model, EnvironmentID: *environmentID, Optimizer: *optimizer}, &s); err != nil {
			return err
		}
		fmt.Fprintln(out, s.ID)
		return nil
	case "optimizer":
		if len(args) < 2 || len(args) > 3 {
			return fmt.Errorf("usage: freeloop optimizer <session> [id|off]")
		}
		if len(args) == 3 {
			return c.Call("sessions.setOptimizer", map[string]any{"id": args[1], "optimizer": args[2]}, nil)
		}
		var ses session.Session
		if err := c.Call("sessions.get", map[string]any{"id": args[1]}, &ses); err != nil {
			return err
		}
		var list []engine.OptimizerInfo
		if err := c.Call("sessions.optimizers", map[string]any{"id": args[1]}, &list); err != nil {
			return err
		}
		fmt.Fprintf(out, "%s off\n", marker(ses.Optimizer == ""))
		for _, o := range list {
			fmt.Fprintf(out, "%s %s  %s", marker(ses.Optimizer == o.ID), o.ID, oneLine(o.Name))
			if o.Reason != "" {
				fmt.Fprintf(out, " (%s)", oneLine(o.Reason))
			}
			fmt.Fprintln(out)
		}
		return nil
	case "import":
		fs := flag.NewFlagSet("import", flag.ContinueOnError)
		profile := fs.String("profile", config.ClaudeCodePresetID, "the external agent's profile")
		if err := fs.Parse(args[1:]); err != nil {
			return err
		}
		folder, id := fs.Arg(0), fs.Arg(1)
		if folder != "" {
			abs, err := filepath.Abs(folder)
			if err != nil {
				return err
			}
			folder = abs
		}
		if id != "" {
			var ses session.Session
			if err := c.Call("sessions.import", map[string]any{"profileId": *profile, "folder": folder, "id": id}, &ses); err != nil {
				return err
			}
			fmt.Fprintln(out, ses.ID)
			return nil
		}
		var list []engine.AgentSession
		if err := c.Call("sessions.importable", map[string]any{"profile": *profile, "folder": folder}, &list); err != nil {
			return err
		}
		for _, s := range list {
			state := "new"
			switch {
			case s.SessionID != "":
				state = "imported"
			case s.Missing:
				state = "folder gone"
			}
			// The ID is the agent's own, as is everything else here (audit #41).
			fmt.Fprintf(out, "%s  %s  %s  %s  %s\n", oneLine(s.ID), s.UpdatedAt.Local().Format("2006-01-02 15:04"), state, oneLine(s.Folder), oneLine(s.Title))
		}
		return nil
	case "prompt":
		if len(args) < 3 {
			return fmt.Errorf("usage: freeloop prompt <session> <text…>")
		}
		return prompt(c, args[1], strings.Join(args[2:], " "), out)
	case "events":
		fs := flag.NewFlagSet("events", flag.ContinueOnError)
		after := fs.Int64("after", 0, "only events after this seq")
		if len(args) < 2 {
			return fmt.Errorf("usage: freeloop events <session> [-after n]")
		}
		if err := fs.Parse(args[2:]); err != nil {
			return err
		}
		var evs []json.RawMessage
		if err := c.Call("sessions.events", map[string]any{"id": args[1], "after": *after}, &evs); err != nil {
			return err
		}
		for _, ev := range evs {
			fmt.Fprintln(out, string(ev))
		}
		return nil
	case "approvals":
		var pending []permission.Request
		if err := c.Call("approvals.list", nil, &pending); err != nil {
			return err
		}
		for _, r := range pending {
			var opts []string
			for _, o := range r.Options {
				// An external agent names its own options (audit #41).
				opts = append(opts, oneLine(o.ID))
			}
			title := oneLine(r.Title)
			if r.Subagent != nil {
				title = asks(r.Subagent.Name, title)
			}
			fmt.Fprintf(out, "%s  %s  %s  [%s]\n", r.ID, r.SessionID, title, strings.Join(opts, " "))
		}
		return nil
	case "approve", "deny":
		if len(args) < 2 {
			return fmt.Errorf("usage: freeloop %s <request>", args[0])
		}
		option := ""
		if args[0] == "approve" && len(args) > 2 {
			option = args[2]
		}
		if option == "" {
			var pending []permission.Request
			if err := c.Call("approvals.list", nil, &pending); err != nil {
				return err
			}
			option = defaultOption(pending, args[1], args[0] == "deny")
		}
		return c.Call("approvals.decide", map[string]any{"requestId": args[1], "optionId": option}, nil)
	}
	return fmt.Errorf("unknown command %q; see freeloop help", args[0])
}

// check runs freeloop check and returns its exit code (SEC-018): 0 allowed, 2 asked,
// 3 denied, so a script can tell them from an error.
func check(c *rpc.Client, args []string, out io.Writer) (int, error) {
	fs := flag.NewFlagSet("check", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	sid := fs.String("session", "", "a session's ID")
	project := fs.String("project", "", "a project folder (the current folder when neither is given)")
	profile := fs.String("profile", "", "the profile a new session would have")
	environmentID := fs.String("environment", "", "the environment a new session would have")
	mode := fs.String("mode", "", "ask, accept_edits, plan, auto or bypass")
	asJSON := fs.Bool("json", false, "print the verdict as JSON")
	const how = "usage: freeloop check [-session id | -project folder] [-profile p] [-mode m] [-json] <tool> <command|path>"
	if err := fs.Parse(args); err != nil {
		return 0, fmt.Errorf("%v\n%s", err, how)
	}
	rest := fs.Args()
	if len(rest) < 2 {
		return 0, errors.New(how)
	}
	q := engine.PolicyQuery{SessionID: *sid, ProfileID: *profile, EnvironmentID: *environmentID, Mode: *mode, Tool: rest[0]}
	if q.SessionID == "" {
		root, err := filepath.Abs(cmp.Or(*project, "."))
		if err != nil {
			return 0, err
		}
		q.ProjectRoot = root
	}
	what := strings.Join(rest[1:], " ")
	switch strings.ToLower(rest[0]) {
	case "shell", "bash":
		q.Command = what
	default:
		q.Path = what
	}
	var v engine.PolicyCheck
	if err := c.Call("policy.check", q, &v); err != nil {
		return 0, err
	}
	if *asJSON {
		b, _ := json.MarshalIndent(v, "", "  ")
		fmt.Fprintln(out, string(b))
	} else {
		fmt.Fprintln(out, checkText(v))
	}
	switch v.Outcome {
	case string(permission.Allowed):
		return 0, nil
	case string(permission.Denied):
		return 3, nil
	}
	return 2, nil
}

// checkText is a verdict in a few lines.
func checkText(v engine.PolicyCheck) string {
	head := map[string]string{"allowed": "Allowed", "denied": "Denied", permission.Ask: "Asks you"}[v.Outcome]
	lines := []string{fmt.Sprintf("%s: %s", cmp.Or(head, v.Outcome), v.Reason)}
	if v.Rule != nil {
		lines = append(lines, fmt.Sprintf("  rule: %s (%s, %s)", v.Rule, v.Rule.Scope, cmp.Or(v.Rule.Source, "no file")))
	}
	for _, r := range v.Overruled {
		lines = append(lines, fmt.Sprintf("  overruled: %s (%s)", r, r.Scope))
	}
	for _, r := range v.Pending {
		lines = append(lines, fmt.Sprintf("  waits for your approval: %s (%s)", r, r.Source))
	}
	if len(v.Hooks) > 0 {
		lines = append(lines, fmt.Sprintf("  %d hook(s) would still run and could deny it, or make it ask by failing", len(v.Hooks)))
	}
	for _, a := range v.Agent {
		lines = append(lines, "  note: "+a)
	}
	lines = append(lines, fmt.Sprintf("  in %s mode, %s, harness %s", v.Mode, v.Root, v.Harness))
	return strings.Join(lines, "\n")
}

// defaultOption is the once-only answer of a request: an external agent names
// its own options, so the kind says which is which.
func defaultOption(pending []permission.Request, id string, deny bool) string {
	kind := "allow_once"
	if deny {
		kind = "reject_once"
	}
	for _, r := range pending {
		if r.ID != id {
			continue
		}
		for _, o := range r.Options {
			if o.Kind == kind {
				return o.ID
			}
		}
	}
	return kind
}

// prompt sends a message and prints the agent's reply as it streams, and
// tool calls and requests waiting for the user as they come, until the
// turn ends, and the project's check after it, when it has one. A message
// may have to wait for the end of a turn first, as for one the agent began
// by itself (HRN-026), of which only its requests are printed.
func prompt(c *rpc.Client, sid, text string, out io.Writer) error {
	// The reply starts after the session's last event. Its record says which that is, but
	// for the last chunks of a reply, which may be pages: the app gives at most
	// engine.MaxEventsPage at a time.
	var ses session.Session
	if err := c.Call("sessions.get", map[string]any{"id": sid}, &ses); err != nil {
		return err
	}
	after := ses.LastSeq
	for {
		var page []event.Event
		if err := c.Call("sessions.events", map[string]any{"id": sid, "after": after}, &page); err != nil {
			return err
		}
		if len(page) == 0 {
			break
		}
		after = page[len(page)-1].Seq
	}
	var sent engine.PromptResult
	if err := c.Call("sessions.prompt", map[string]any{"id": sid, "text": text}, &sent); err != nil {
		return err
	}
	waits := sent.Queued
	stop := ""
	// What the agent said since the last line that is not its own.
	var said event.Said
	for deadline := time.Now().Add(time.Hour); time.Now().Before(deadline); {
		var evs []event.Event
		if err := c.Call("sessions.wait", map[string]any{"id": sid, "after": after, "timeoutMs": 30000}, &evs); err != nil {
			return err
		}
		for _, ev := range evs {
			after = ev.Seq
			var d map[string]any
			json.Unmarshal(ev.Data, &d)
			if waits {
				switch msg := fmt.Sprint(d["message"]); {
				case ev.Type == event.UserMessageChunk:
					waits = d["via"] != nil // which one of the app's own says
				case ev.Type == event.Notice && strings.Contains(msg, "not sent"):
					return errors.New(oneLine(msg))
				}
				if ev.Type != event.PermissionRequested {
					continue
				}
			}
			switch ev.Type {
			case event.AgentMessageChunk:
				var m event.MessageChunk
				json.Unmarshal(ev.Data, &m)
				fmt.Fprint(out, said.Add(m))
			case event.ToolCall:
				said.Reset()
				fmt.Fprintf(out, "\n[%s]\n", oneLine(fmt.Sprint(d["title"])))
			case event.PermissionRequested:
				said.Reset()
				title := oneLine(fmt.Sprint(d["title"]))
				if sub, ok := d["subagent"].(map[string]any); ok {
					title = asks(fmt.Sprint(sub["name"]), title)
				}
				fmt.Fprintf(out, "\n[waiting for approval: %s; freeloop approve %v]\n", title, d["requestId"])
			case event.Error:
				fmt.Fprintf(out, "\n[error: %s]\n", oneLine(fmt.Sprint(d["message"])))
			case event.TurnEnded:
				fmt.Fprintln(out)
				stop, _ = d["stopReason"].(string)
				// The project's check follows (HRN-024): the session is not done yet.
				if checking, _ := d["checking"].(bool); !checking {
					return endedTurn(stop)
				}
			case event.TurnCheck:
				var c event.TurnCheckData
				json.Unmarshal(ev.Data, &c)
				switch c.Status {
				case event.CheckRunning:
					fmt.Fprintf(out, "[check: %s]\n", oneLine(c.Command))
				case event.CheckPassed, event.CheckUnchanged:
					return endedTurn(stop)
				default:
					fmt.Fprint(out, c.Output)
					// The agent goes on with the failure, and the check runs again.
					if !c.Over() {
						fmt.Fprintf(out, "[check: failed; sent back to the agent, round %d of %d]\n", c.Round+1, c.Rounds)
						continue
					}
					return fmt.Errorf("the check did not pass: %s", c.Status)
				}
			}
		}
	}
	return fmt.Errorf("gave up waiting for the turn to end")
}

// endedTurn is what a turn that ended for a reason makes of the command.
func endedTurn(stop string) error {
	if stop != "" && stop != "end_turn" {
		return fmt.Errorf("the turn ended: %s", stop)
	}
	return nil
}

// optimizerHookLimit keeps a slow answer from holding up the agent's command.
const optimizerHookLimit = 4 * time.Second

// runOptimizerHook is what an external agent runs before a shell command, through
// the plugin Freeloop gives it: it hands the command to the app, and prints, as the
// agent's hook format has it, that a deny rule refuses the command (issue 186) or a token
// optimizer's rewrite of it (HRN-019). It never says that a command may run, and on any
// failure says nothing: the command is then as the agent has it, under the deny rules the
// agent was started with.
func runOptimizerHook(args []string, in io.Reader, out io.Writer) {
	if len(args) != 2 {
		return
	}
	sock, sid := args[0], args[1]
	var hook struct {
		ToolInput map[string]any `json:"tool_input"`
		// Cwd is the folder the agent runs the command in, which its paths are judged
		// from: the agent's shell keeps a cd.
		Cwd string `json:"cwd"`
		// Call is the tool call's ID, which the refusal is recorded under.
		Call string `json:"tool_use_id"`
	}
	if json.NewDecoder(in).Decode(&hook) != nil {
		return
	}
	command, _ := hook.ToolInput["command"].(string)
	if command == "" {
		return
	}
	cwd, call := hook.Cwd, hook.Call
	type answer struct {
		Command string `json:"command"`
		Refused string `json:"refused"`
	}
	done := make(chan answer, 1)
	go func() {
		var res answer
		defer func() { done <- res }()
		c, err := rpc.Dial(sock)
		if err != nil {
			return
		}
		defer c.Close()
		if c.Call("sessions.rewriteForAgent", map[string]any{"id": sid, "command": command, "cwd": cwd, "call": call}, &res) != nil {
			res = answer{}
		}
	}()
	var got answer
	select {
	case got = <-done:
	case <-time.After(optimizerHookLimit):
	}
	said := map[string]any{"hookEventName": "PreToolUse"}
	switch {
	case got.Refused != "":
		said["permissionDecision"] = "deny"
		said["permissionDecisionReason"] = "FreeLoop's policy refused this: " + got.Refused
	case got.Command != "":
		hook.ToolInput["command"] = got.Command
		said["updatedInput"] = hook.ToolInput
	default:
		return
	}
	json.NewEncoder(out).Encode(map[string]any{"hookSpecificOutput": said})
}
