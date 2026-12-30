package environment

import (
	"archive/tar"
	"bytes"
	"io"
	"strings"
	"testing"
)

// ENV-012: the same recipe is built once, and another one gets another name. The user's image
// counts by what it is now, not by its name alone.
func TestBoxImage(t *testing.T) {
	base := baseImage("node:x", "relay").name()
	names := map[string]string{}
	for what, i := range map[string]boxImage{
		"the app's own":        baseImage("node:x", "relay"),
		"another relay":        baseImage("node:x", "relay 2"),
		"the tools":            agentImage(base, "", "", "", 501, 20),
		"another user":         agentImage(base, "", "", "", 1000, 1000),
		"an agent":             agentImage(base, "@a/b@1.0.0", "", "", 501, 20),
		"its next version":     agentImage(base, "@a/b@1.0.1", "", "", 501, 20),
		"on the user's image":  agentImage(base, "@a/b@1.0.0", "golang:1", "sha256:a", 501, 20),
		"when that is another": agentImage(base, "@a/b@1.0.0", "golang:1", "sha256:b", 501, 20),
	} {
		if other, ok := names[i.name()]; ok {
			t.Errorf("%s and %s have one name, %s", what, other, i.name())
		}
		names[i.name()] = what
	}
	i := agentImage(base, "@a/b@1.0.0", "Ghcr.io/Some/Image:1@sha256:abc", "sha256:a", 501, 20)
	if n := i.name(); n != i.name() || !strings.HasPrefix(n, "freeloop-sandbox:a-b-on-ghcr-io-some-image-1-sha256-abc-") || len(n) > len("freeloop-sandbox:")+128 {
		t.Errorf("its name is %s", n)
	}
	if got := strings.Count(i.dockerfile(), "\nLABEL app=freeloop freeloop.sandbox=\"@a/b on Ghcr.io/Some/Image:1@sha256:abc\"\n"); got != 2 {
		t.Errorf("%d of its two stages say what it is:\n%s", got, i.dockerfile())
	}

	// Everything the steps copy is in what Docker gets, and may be run.
	b, err := baseImage("node:x", "relay").context()
	if err != nil {
		t.Fatal(err)
	}
	files := map[string]string{}
	for r := tar.NewReader(bytes.NewReader(b)); ; {
		h, err := r.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		text, _ := io.ReadAll(r)
		files[h.Name] = string(text)
		if h.Mode&0o111 == 0 {
			t.Errorf("%s cannot be run", h.Name)
		}
	}
	for line := range strings.SplitSeq(files["Dockerfile"], "\n") {
		words := strings.Fields(line)
		if len(words) < 3 || words[0] != "COPY" {
			continue
		}
		for _, f := range words[1 : len(words)-1] {
			if files[f] == "" {
				t.Errorf("%s is not there to copy", f)
			}
		}
	}
}

// What the user reads when an image cannot be built is the reason, whichever builder said it.
func TestBuildSaid(t *testing.T) {
	for name, c := range map[string][2]string{
		"an own word, from the old builder": {"Step 9/15 : RUN [\"/bin/sh\",\"-ec\",\"echo \\\"FreeLoop: It does not run.\\\"\"]\n ---> Running in 8848e049354d\n\x1b[91mnode: not found\n\x1b[0mFreeLoop: It does not run.\n ---> Removed intermediate container 8848\nThe command '/bin/sh -ec echo \"FreeLoop: It does not run.\"' returned a non-zero code: 1\n", "It does not run."},
		"one from BuildKit":                 {"------\n > [2/3] RUN [\"/bin/sh\",\"-ec\",\"echo \\\"FreeLoop: It does not run.\\\"\"]:\n0.312 FreeLoop: It does not run.\n------\nERROR: failed to solve: process \"/bin/sh -ec echo\" did not complete successfully: exit code: 1\n", "It does not run."},
		"one from a newer BuildKit":         {"#5 [2/2] RUN [\"/bin/sh\",\"-ec\",\"echo x\"]\n#5 0.071 FreeLoop: It does not run.\n#5 ERROR: process \"/bin/sh -ec echo x\" did not complete successfully: exit code: 1\n------\n > [2/2] RUN [\"/bin/sh\"]:\n0.071 FreeLoop: It does not run.\n------\nDockerfile:2\nERROR: failed to build: failed to solve: process \"/bin/sh -ec echo\" did not complete successfully: exit code: 1\n", "It does not run."},
		"another failure there":             {"#5 [2/2] RUN x\n#5 0.4 added 1 package\n#5 0.9 npm error code E404\n#5 ERROR: process \"x\" did not complete successfully: exit code: 1\n------\n > [2/2] RUN x:\n0.900 npm error code E404\n0.901 npm error 404 Not Found\n------\nDockerfile:2\n--------------------\n   1 |     FROM y\n   2 | >>> RUN x\n--------------------\nERROR: failed to build: failed to solve: process \"x\" did not complete successfully: exit code: 1\n", "npm error code E404 | npm error 404 Not Found"},
		"a download that failed":            {"#2 [internal] load metadata for docker.io/library/node:26\n#2 ERROR: failed to do request: no such host\n------\n > [internal] load metadata for docker.io/library/node:26:\n------\nDockerfile:1\n--------------------\n   1 | >>> FROM node:26\n--------------------\nERROR: failed to build: failed to solve: node:26: failed to resolve source metadata: no such host\n", "node:26: failed to resolve source metadata: no such host"},
		"a step that said nothing":          {"------\n > [2/2] RUN x:\n------\nERROR: failed to build: failed to solve: process \"/bin/sh -ec if \\\"$x\\\"; then exit 1; fi\" did not complete successfully: exit code: 1\n", "did not complete successfully: exit code: 1"},
		"another failure":                   {"Step 2/3 : RUN x\n ---> Running in 1\nnpm error code E404\nnpm error 404 Not Found\n ---> Removed intermediate container 1\nThe command 'x' returned a non-zero code: 1\n", "npm error code E404 | npm error 404 Not Found"},
	} {
		if got := buildSaid(c[0]); got != c[1] {
			t.Errorf("%s: %q", name, got)
		}
	}
}
