package archtest

import (
	"bytes"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"
)

// What CI does when a download breaks off or GitHub has no runner free (NFR-REL-003). Both
// happen on GitHub alone and only now and then, so what answers them is tried here, on
// programs that stand in for go, gh and sleep.

// standIns returns an environment whose PATH starts with the given shell scripts, by name.
// Each finds the folder it may leave notes in as $NOTES.
func standIns(t *testing.T, scripts map[string]string) (env []string, notes string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("CI's jobs that use these scripts on Windows run them in Git Bash; the scripts are the same")
	}
	bin, notes := t.TempDir(), t.TempDir()
	for name, body := range scripts {
		if err := os.WriteFile(filepath.Join(bin, name), []byte("#!/bin/sh\n"+body+"\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	return append(os.Environ(), "PATH="+bin+string(os.PathListSeparator)+os.Getenv("PATH"), "NOTES="+notes), notes
}

// run runs a program to its end and returns its exit status and all it said.
func run(t *testing.T, env []string, name string, args ...string) (status int, said string) {
	t.Helper()
	cmd := exec.Command(name, args...)
	cmd.Env = env
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &out
	err := cmd.Run()
	var exit *exec.ExitError
	if err != nil && !errors.As(err, &exit) {
		t.Fatal(err)
	}
	return cmd.ProcessState.ExitCode(), out.String()
}

func noted(t *testing.T, notes, name string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(notes, name))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
	return strings.TrimSpace(string(b))
}

func TestCITriesADownloadAgain(t *testing.T) {
	// download fails with status 7 until its nth run, and says what it was asked for.
	const download = `echo "$@" >> "$NOTES/runs"; [ "$(grep -c . "$NOTES/runs")" -ge "$WORKS_AT" ] || exit 7`
	for _, c := range []struct {
		name, ci, worksAt string
		status, runs      int
		pauses            string
	}{
		{"it works at once", "true", "1", 0, 1, ""},
		{"it breaks off twice", "true", "3", 0, 3, "10\n20"},
		{"it never works, and its own status is the answer", "true", "9", 7, 3, "10\n20"},
		{"at home whoever ran it sees it at once", "", "3", 7, 1, ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			env, notes := standIns(t, map[string]string{"download": download, "sleep": `echo "$1" >> "$NOTES/pauses"`})
			status, said := run(t, append(env, "CI="+c.ci, "WORKS_AT="+c.worksAt), "sh", filepath.Join(root, "scripts/retry.sh"), "download", "two words", "x")
			if status != c.status {
				t.Errorf("status %d, want %d: %s", status, c.status, said)
			}
			if got := strings.Split(noted(t, notes, "runs"), "\n"); len(got) != c.runs || got[0] != "two words x" {
				t.Errorf("ran %q, want %d times", got, c.runs)
			}
			if got := noted(t, notes, "pauses"); got != c.pauses {
				t.Errorf("paused %q, want %q", got, c.pauses)
			}
		})
	}
}

// The job lists are GitHub's own answers for two dry runs of 2026-12-27, cut to the
// fields that count: #326, where three jobs got no Mac, and #327, where agents failed.
const (
	jobsNoMac = `{"jobs":[
		{"name":"test","conclusion":"success","runner_name":"GitHub Actions 1000003608"},
		{"name":"build","conclusion":"cancelled","runner_name":""},
		{"name":"appcheck","conclusion":"cancelled","runner_name":""},
		{"name":"agents","conclusion":"cancelled","runner_name":""},
		{"name":"proven","conclusion":"skipped","runner_name":null},
		{"name":"release","conclusion":"skipped","runner_name":null}]}`
	jobsFailed = `{"jobs":[
		{"name":"build","conclusion":"success","runner_name":"GitHub Actions 1000003638"},
		{"name":"agents","conclusion":"failure","runner_name":"GitHub Actions 1000003627"},
		{"name":"release","conclusion":"skipped","runner_name":null}]}`
)

func TestCIRunsJobsWithoutARunnerAgain(t *testing.T) {
	var wf struct {
		On struct {
			WorkflowRun struct {
				Workflows, Types []string
			} `yaml:"workflow_run"`
		} `yaml:"on"`
		Permissions map[string]string `yaml:"permissions"`
		Jobs        map[string]struct {
			If          string            `yaml:"if"`
			Permissions map[string]string `yaml:"permissions"`
			Steps       []struct {
				Uses string            `yaml:"uses"`
				Run  string            `yaml:"run"`
				Env  map[string]string `yaml:"env"`
			} `yaml:"steps"`
		} `yaml:"jobs"`
	}
	if err := yaml.Unmarshal([]byte(readRepo(t, ".github/workflows/rerun.yml")), &wf); err != nil {
		t.Fatal(err)
	}

	// It starts from main's own file after any run of CI, a stranger's included, so it may do
	// one thing only and takes in nothing a branch holds.
	job, ok := wf.Jobs["again"]
	if !ok || len(wf.Jobs) != 1 || len(job.Steps) != 1 || job.Steps[0].Uses != "" {
		t.Fatalf("want one job, again, with one step that uses no action: %+v", wf.Jobs)
	}
	if wf.Permissions == nil || len(wf.Permissions) != 0 || len(job.Permissions) != 1 || job.Permissions["actions"] != "write" {
		t.Errorf("its token may do more than start runs: %v, %v", wf.Permissions, job.Permissions)
	}
	if strings.Contains(job.Steps[0].Run, "${{") {
		t.Error("the script takes a value of the run straight into its text")
	}
	for _, v := range job.Steps[0].Env {
		if strings.Contains(v, "secrets.") {
			t.Errorf("it gets a secret: %s", v)
		}
	}
	if got := wf.On.WorkflowRun; len(got.Workflows) != 1 || got.Workflows[0] != "CI" || !strings.HasPrefix(readRepo(t, ".github/workflows/ci.yml"), "name: CI\n") {
		t.Errorf("it follows %v, not CI", got.Workflows)
	}
	for _, want := range []string{"conclusion == 'failure'", "event != 'pull_request'", "run_attempt < 30"} {
		if !strings.Contains(job.If, want) {
			t.Errorf("its if: has no %s: %s", want, job.If)
		}
	}

	if _, err := exec.LookPath("jq"); err != nil {
		t.Skip("no jq here to answer as gh api --jq does")
	}
	// gh answers with the list of jobs, then with the run as it is after the pause.
	const gh = `case "$1 $2" in
"api repos/o/r/actions/runs/42/jobs"*) printf '%s' "$JOBS" | jq -r "$4" ;;
"api repos/o/r/actions/runs/42") printf '%s' "$NOW" | jq -r "$4" ;;
"run rerun") echo "$@" >> "$NOTES/reruns" ;;
*) echo "gh was not expected to be asked: $*" >&2; exit 1 ;;
esac`
	const still = `{"status":"completed","run_attempt":2}`
	for _, c := range []struct {
		name, jobs, now, rerun, says string
	}{
		{"no Mac for three jobs", jobsNoMac, still, "run rerun 42 --failed", "for build, appcheck, agents: started again, attempt 3 of 30."},
		{"a job failed", jobsFailed, still, "", "a job failed"},
		{"one failed and one got no runner", strings.Replace(jobsNoMac, `"success"`, `"failure"`, 1), still, "", "a job failed"},
		{"a job was cancelled at work", strings.Replace(jobsNoMac, `"cancelled","runner_name":""`, `"cancelled","runner_name":"GitHub Actions 7"`, 1), still, "", "a job failed"},
		{"someone was quicker", jobsNoMac, `{"status":"in_progress","run_attempt":3}`, "", "already"},
	} {
		t.Run(c.name, func(t *testing.T) {
			env, notes := standIns(t, map[string]string{"gh": gh, "sleep": `echo "$1" >> "$NOTES/pauses"`})
			env = append(env, "GH_REPO=o/r", "RUN=42", "ATTEMPT=2", "JOBS="+c.jobs, "NOW="+c.now, "GITHUB_STEP_SUMMARY="+filepath.Join(notes, "summary"))
			// As a runner runs a step on Linux.
			status, said := run(t, env, "bash", "-e", "-c", job.Steps[0].Run)
			if status != 0 {
				t.Fatalf("status %d: %s", status, said)
			}
			if got := noted(t, notes, "reruns"); got != c.rerun {
				t.Errorf("asked GitHub for %q, want %q", got, c.rerun)
			}
			if got := noted(t, notes, "summary"); !strings.Contains(got, c.says) {
				t.Errorf("the run's page says %q, not %q", got, c.says)
			}
			if got := noted(t, notes, "pauses"); (got != "") != (c.says != "a job failed") {
				t.Errorf("paused %q", got)
			}
		})
	}
}
