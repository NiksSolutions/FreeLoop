package main

import (
	"log"
	"os"
	"os/exec"
	"strings"
	"testing"

	"github.com/FinanceNik/Freeloop/internal/config"
)

const crashSecret = "sk-test-crash-0123456789abcdefghij"

// A crash's trace is written by the Go runtime itself, past the log's redaction. It
// must not reach the log as it is (NFR-SEC-001): it waits in the standard error file
// and goes into the log at the next start, once the engine can say what is secret.
func TestACrashReachesTheLogWithoutItsSecrets(t *testing.T) {
	if dir := os.Getenv("TEST_CRASH_DATA_DIR"); dir != "" {
		startLog(dir)
		done := make(chan struct{})
		go func() { panic("the provider said: bad key " + crashSecret) }()
		<-done
	}
	dir := t.TempDir()
	cmd := exec.Command(os.Args[0], "-test.run=^TestACrashReachesTheLogWithoutItsSecrets$")
	cmd.Env = append(os.Environ(), "TEST_CRASH_DATA_DIR="+dir, "FREELOOP_DEV=")
	if out, err := cmd.CombinedOutput(); err == nil {
		t.Fatalf("the crashing run ended well:\n%s", out)
	}
	if b, _ := os.ReadFile(config.LogPath(dir)); strings.Contains(string(b), crashSecret) {
		t.Fatalf("the secret is in the log:\n%s", b)
	}
	if b, _ := os.ReadFile(config.StderrPath(dir)); !strings.Contains(string(b), "panic: the provider said") {
		t.Fatalf("no crash in the standard error file:\n%s", b)
	}

	// The next start, which knows the secret once its engine is open. This test's own
	// standard error and log stay where they were.
	t.Setenv("FREELOOP_DEV", "")
	redirect := redirectStderr
	redirectStderr = func(*os.File) error { return nil }
	t.Cleanup(func() { redirectStderr = redirect; log.SetOutput(os.Stderr) })
	logs := startLog(dir)
	t.Cleanup(logs.close)
	logs.knowSecrets(func(s string) string { return strings.ReplaceAll(s, crashSecret, "[REDACTED]") })
	b, err := os.ReadFile(config.LogPath(dir))
	if err != nil {
		t.Fatal(err)
	}
	text := string(b)
	if !strings.Contains(text, "panic: the provider said: bad key [REDACTED]") || !strings.Contains(text, "goroutine ") {
		t.Errorf("the crash is not in the log, redacted:\n%s", text)
	}
	if strings.Contains(text, crashSecret) {
		t.Errorf("the secret is in the log:\n%s", text)
	}
	if b, _ := os.ReadFile(config.StderrPath(dir)); len(b) != 0 {
		t.Errorf("the standard error file still holds:\n%s", b)
	}
}
