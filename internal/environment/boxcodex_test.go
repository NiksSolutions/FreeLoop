package environment

import (
	"os/exec"
	"strings"
	"testing"
)

// ENV-012: Codex is told to ask before its commands, whatever its adapter had it do, and to
// leave out its own sandbox, which cannot start in a container. All else reaches it as sent.
func TestBoxCodexAsks(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("no Node.js")
	}
	lines := []struct{ sent, want string }{
		{`{"id":1,"method":"thread/start","params":{"cwd":"/p","approvalPolicy":"never","sandbox":"workspace-write"}}`,
			`{"id":1,"method":"thread/start","params":{"cwd":"/p","approvalPolicy":"untrusted","sandbox":"danger-full-access"}}`},
		{`{"id":2,"method":"thread/resume"}`, `{"id":2,"method":"thread/resume","params":{"approvalPolicy":"untrusted","sandbox":"danger-full-access"}}`},
		{`{"id":3,"method":"turn/start","params":{"sandboxPolicy":{"type":"readOnly"},"input":["ü"]}}`,
			`{"id":3,"method":"turn/start","params":{"sandboxPolicy":{"type":"externalSandbox","networkAccess":"enabled"},"input":["ü"],"approvalPolicy":"untrusted"}}`},
		{`{"id":4, "result":{"method":"turn/start"}}`, `{"id":4, "result":{"method":"turn/start"}}`},
		{`{"id":5, "method":"constructor","params":{}}`, `{"id":5, "method":"constructor","params":{}}`},
		{`null`, `null`},
		{`not { JSON`, `not { JSON`},
		{``, ``},
	}
	var sent, want strings.Builder
	for _, l := range lines {
		sent.WriteString(l.sent + "\n")
		want.WriteString(l.want + "\n")
	}
	// In pieces that end anywhere, in the middle of a letter too.
	const pieces = `const { byLine } = require("./box/codex.js");
const { Readable } = require("node:stream");
const all = require("node:fs").readFileSync(0);
Readable.from((function* () { for (let i = 0; i < all.length; i += 7) yield all.subarray(i, i + 7); })()).pipe(byLine()).pipe(process.stdout);`
	cmd := exec.Command(node, "-e", pieces)
	cmd.Stdin = strings.NewReader(sent.String() + "an end")
	out, err := cmd.CombinedOutput()
	if err != nil || string(out) != want.String()+"an end" {
		t.Errorf("Codex is sent\n%s\nwant\n%s\n%v", out, want.String(), err)
	}
}
