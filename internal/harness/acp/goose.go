package acp

import (
	"context"
	"encoding/json"
	"log"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/FinanceNik/Freeloop/internal/config"
	"github.com/FinanceNik/Freeloop/internal/environment"
	"github.com/FinanceNik/Freeloop/internal/harness"
	"github.com/FinanceNik/Freeloop/internal/permission"
)

// goose calls everything it does "other" and never uses the app's files or terminals, so what
// its own tools do is read here from a call's tool and input: its shell is a command and its
// write a change of the file it names, for the rules about commands and paths and for the
// protected paths (SEC-002, SEC-005; issue 176). Which tool it is goose says in the mark it
// puts on a call it reports, and in a question's title, which it writes from the tool's name.
// A subagent's question has the title alone.
//
// goose can also run another agent as its provider, in its model's place (Claude Code, Codex,
// Copilot CLI and others). It passes on what that one asks, with the agent's title where the
// tool's name would stand, which may be its model's words (passedOn). Read in the source of
// goose 1.57.0; TestGooseKeepsToTheRules and TestGooseOnAnotherAgent hold the pinned version
// to it.

// gooseTool is a tool of goose's own. The zero value is none.
type gooseTool struct {
	// extension is the one of goose's extensions that has it, whose name goose leaves out of
	// the tool's.
	extension string
	// kind is what it does, where goose's "other" says too little.
	kind permission.Kind
	// file is the part of its input that names the file or folder it opens.
	file string
	// script says it runs other tools and asks about none of them.
	script bool
	// delegates says it starts a subagent, and with it the programs of a recipe it names or
	// the agent that is its provider, which goose does not ask about.
	delegates bool
	// foreign is true for passedOn alone.
	foreign bool
}

// passedOn is a call of the agent goose runs as its provider. What it does only its input may
// say, in that agent's way, so nothing lets it through but the user.
var passedOn = gooseTool{foreign: true}

// gooseAgents are goose's providers that are agents.
var gooseAgents = []string{"amp-acp", "claude-acp", "claude-code", "codex", "codex-acp", "copilot-acp", "cursor-agent", "gemini-cli", "pi-acp"}

var gooseTools = map[string]gooseTool{
	"shell":      {extension: "developer", kind: permission.KindExecute},
	"write":      {extension: "developer", kind: permission.KindEdit, file: "path"},
	"edit":       {extension: "developer", kind: permission.KindEdit, file: "path"},
	"tree":       {extension: "developer", kind: permission.KindRead, file: "path"},
	"read_image": {extension: "developer", kind: permission.KindRead, file: "source"},
	"analyze":    {extension: "analyze", kind: permission.KindRead, file: "path"},

	"delegate":   {extension: "summon", delegates: true},
	"load":       {extension: "summon"},
	"load_skill": {extension: "skills"},

	// Code Mode, which the user turns on in goose.
	"execute_javascript":   {extension: "code_execution", kind: permission.KindExecute, script: true},
	"list_functions":       {extension: "code_execution"},
	"get_function_details": {extension: "code_execution"},
}

// gooseCall is the tool of a call goose marked with this name: github__create_issue for an MCP
// server's, shell for one of goose's own, whose extension goose then says apart. From an agent
// that is goose's provider the name is that agent's title. A name with no extension is one too,
// or one goose's model got wrong and goose repairs: functions.shell, developer.shell.
func gooseCall(name, extension, provider string) calledTool {
	if name == "" {
		return calledTool{}
	}
	tool, repaired := gooseNamed(name)
	switch {
	case extension == "" && !repaired, slices.Contains(gooseAgents, provider):
		tool = calledTool{mcp: tool.mcp, goose: passedOn}
	case extension != "" && !strings.Contains(name, "__") && tool.goose == passedOn:
		// A tool of goose's own that the app does not know.
		tool = calledTool{said: true}
	}
	tool.title = gooseTitle(name)
	return tool
}

// gooseTitle is a tool's name as goose writes it in a title.
func gooseTitle(name string) string {
	return strings.ReplaceAll(strings.Replace(name, "__", ": ", 1), "_", " ")
}

// serverName is the name goose gives an MCP server's extension, which no command's text is.
var serverName = regexp.MustCompile(`^[\w-]+$`)

// gooseNamed is the tool with this name, passedOn when it is no name of goose's. repaired says
// goose has to read it so, and knows no tool by the name as it stands.
func gooseNamed(name string) (tool calledTool, repaired bool) {
	short := strings.TrimSpace(name)
	if rest, ok := strings.CutPrefix(short, "functions."); ok {
		short = rest
	} else if rest, ok := strings.CutPrefix(short, "functions:"); ok {
		short = rest
	}
	server, of, joined := strings.Cut(short, "__")
	if ext, rest, ok := strings.Cut(short, "."); !joined && ok && gooseTools[rest].extension == ext {
		short = rest
	}
	if own, ok := gooseTools[short]; ok {
		// A script may call an MCP server's tools.
		return calledTool{said: !own.script, goose: own}, short != name
	}
	if !joined || of == "" || !serverName.MatchString(server) {
		return calledTool{goose: passedOn}, false
	}
	if server, of, ok := strings.Cut(of, "__"); ok && strings.HasPrefix(short, "mcp__") {
		// As another agent names a server's tool.
		return calledTool{mcp: harness.MCPToolName(server, of), goose: passedOn}, false
	}
	tool = calledTool{mcp: harness.MCPToolName(server, of), said: true}
	// A server may have the name of an extension of goose's: rules for either then hold.
	if own, ok := gooseTools[of]; ok && own.extension == server {
		tool.goose = own
	}
	return tool, false
}

// gooseAsked is the tool goose's question is about. reported is what goose said of the call
// with the question's ID, which can be another call: IDs are the model's server's to give, and
// some give two calls the same. A question about a call goose did not report is a subagent's.
func gooseAsked(title string, reported calledTool) (tool calledTool, subagent bool) {
	// goose writes the tool's name with spaces for its underscores, and what its model
	// wrote follows the dot.
	name, _, _ := strings.Cut(title, " · ")
	asked, _ := gooseNamed(strings.NewReplacer(": ", "__", " ", "_").Replace(strings.TrimSpace(name)))
	switch {
	case reported == (calledTool{}):
		return asked, true
	case reported.goose == passedOn:
		// Its title may name a server's tool to a rule that denies it, and no more.
		return calledTool{mcp: asked.mcp, goose: passedOn}, false
	case title == reported.title || strings.HasPrefix(title, reported.title+" · "):
		return reported, false
	}
	return asked, false
}

// unseen says that what it runs is not in its input as a command.
func (g gooseTool) unseen() bool { return g.script || g.delegates }

// does is what a call with this input does, and what it names the file by, for one that reads
// or changes a file: no string when that is no name the app can read.
func (g gooseTool) does(input any) (kind permission.Kind, file any) {
	in, _ := input.(map[string]any)
	recipe, _ := in["source"].(string)
	provider, _ := in["provider"].(string)
	if g.delegates && recipe+provider != "" || g.foreign && agentCommand(input) != "" {
		return permission.KindExecute, nil
	}
	// A picture's source may be an address, read as browsers do: no matter the case, and
	// spaces and line ends in it do not count.
	if name, ok := in[g.file].(string); ok && g.file == "source" {
		address := strings.ToLower(strings.Map(func(r rune) rune {
			if r <= ' ' {
				return -1
			}
			return r
		}, name))
		switch {
		case strings.HasPrefix(address, "http:"), strings.HasPrefix(address, "https:"):
			return permission.KindFetch, nil
		case strings.HasPrefix(address, "file:"):
			return g.kind, nil
		}
	}
	return g.kind, in[g.file]
}

// gooseDoes is what a call of goose's does. One that starts a subagent on an agent that asks
// nobody runs programs, whether the call names that agent or goose's own settings do.
func (s *session) gooseDoes(g gooseTool, input any) (kind permission.Kind, file any) {
	if g.delegates && s.silentSubagents.Load() {
		return permission.KindExecute, nil
	}
	return g.does(input)
}

// noteSubagents asks goose which provider its own settings give its subagents, in a variable
// or its settings file: by itself it says only the session's (unasked.go). It reads the file
// again for each subagent, so it is asked before each message. One that does not say, as a
// later goose may not, could have any.
func (s *session) noteSubagents(ctx context.Context) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	raw, err := s.conn.CallExtension(ctx, "_goose/unstable/config/read", map[string]any{"key": "GOOSE_SUBAGENT_PROVIDER", "isSecret": false})
	var got struct {
		Value any `json:"value"`
	}
	if err == nil {
		err = json.Unmarshal(raw, &got)
	}
	if err != nil {
		log.Printf("acp: goose does not say its subagents' provider: %v", err)
	}
	provider, _ := got.Value.(string)
	s.silentSubagents.Store(err != nil || slices.ContainsFunc(s.preset.AsksNobody, func(u config.UnaskedSetting) bool {
		return u.Setting == "provider" && slices.Contains(u.Values, provider)
	}))
}

// gooseFolders are the folders goose's subagents were given to work in, where theirs is not
// the session's.
type gooseFolders struct {
	given []string
	// earlier says goose goes on with a session from before it was started here, whose
	// subagents the app did not see start.
	earlier bool
	// unknown says one may work in a folder the app does not know.
	unknown bool
}

// noteDelegate keeps the folder a subagent is given by a call with this input.
func (s *session) noteDelegate(input any) {
	in, _ := input.(map[string]any)
	resumed, _ := in["resume"].(string)
	folder, _ := in["working_dir"].(string)
	at, ok := "", false
	if folder != "" {
		if at, ok = environment.Opened(s.env.Root(), folder); ok {
			at = s.env.Resolve(at)
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if resumed != "" && s.subagents.earlier || folder != "" && !ok {
		s.subagents.unknown = true
	}
	if ok && !slices.Contains(s.subagents.given, at) {
		s.subagents.given = append(s.subagents.given, at)
	}
}

// gooseFiles is the file goose opens by a name, as goose finds it: from the session's folder
// when the name is not absolute. A subagent may work in another, and its question does not
// say which subagent asks, so there it is each file the name may stand for. unsaid is true
// when it may stand for one that is not among them.
func (s *session) gooseFiles(file any, subagent bool) (files []string, unsaid bool) {
	name, ok := file.(string)
	if !ok {
		return nil, true
	}
	folders := []string{s.env.Root()}
	if subagent && !filepath.IsAbs(name) {
		s.mu.Lock()
		folders = append(folders, s.subagents.given...)
		unsaid = s.subagents.unknown
		s.mu.Unlock()
	}
	for _, folder := range folders {
		p, ok := environment.Opened(folder, name)
		if !ok {
			return nil, true
		}
		if p = s.env.Resolve(p); !slices.Contains(files, p) {
			files = append(files, p)
		}
	}
	return files, unsaid
}
