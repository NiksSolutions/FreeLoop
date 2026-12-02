package config

import (
	"os"
	"runtime"
	"strings"
	"testing"
)

// An app left running for weeks keeps its log to a size, not only at launch.
func TestLogFileMovesOnWhileRunning(t *testing.T) {
	dir := t.TempDir()
	f, err := OpenLog(dir)
	if err != nil {
		t.Fatal(err)
	}
	l := NewLogFile(dir, f)
	// Windows deletes no open file, so the folder could not be cleaned up.
	t.Cleanup(func() { l.Close() })
	line := strings.Repeat("x", 1<<20)
	for range 7 {
		if _, err := l.Write([]byte(line)); err != nil {
			t.Fatal(err)
		}
	}
	old, err := os.Stat(LogPath(dir) + ".1")
	if err != nil {
		t.Fatal(err)
	}
	if old.Size() <= maxLogSize {
		t.Errorf("the old log holds %d bytes", old.Size())
	}
	now, err := os.Stat(LogPath(dir))
	if err != nil {
		t.Fatal(err)
	}
	if now.Size() >= maxLogSize {
		t.Errorf("the new log holds %d bytes", now.Size())
	}
}

// The end of the log reaches into the file before when the current one is short,
// and reads only the end of a long one.
func TestLogTailReadsAcrossARotation(t *testing.T) {
	dir := t.TempDir()
	if got, err := LogTail(dir, 5); err != nil || len(got) != 0 {
		t.Fatalf("no log = %v, %v", got, err)
	}
	if err := os.MkdirAll(dir+"/"+LogsDir, 0o700); err != nil {
		t.Fatal(err)
	}
	var old strings.Builder
	old.WriteString(strings.Repeat("y", 1<<20) + "\n") // a long first line, cut when read
	for i := 1; i <= 100; i++ {
		old.WriteString("old " + strings.Repeat("o", i%7) + "\n")
	}
	os.WriteFile(LogPath(dir)+".1", []byte(old.String()), 0o600)
	os.WriteFile(LogPath(dir), []byte("new 1\nnew 2\nnew 3\n"), 0o600)
	got, err := LogTail(dir, 5)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(got, "|") != "old o|old oo|new 1|new 2|new 3" {
		t.Errorf("LogTail = %q", got)
	}
	if got, _ := LogTail(dir, 2); strings.Join(got, "|") != "new 2|new 3" {
		t.Errorf("LogTail(2) = %q", got)
	}
}

// What reaches standard error passes no redaction, so it waits in a file of its own
// and moves into the log only when taken: whole lines while the app runs, so a secret
// is never cut in two between takes, and everything at the next start, when nothing
// writes there any more. Once all of it is taken, the file is emptied.
func TestStandardErrorIsTakenByLines(t *testing.T) {
	dir := t.TempDir()
	s, err := OpenStderr(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	if fi, err := os.Stat(StderrPath(dir)); err != nil || fi.Mode().Perm()&0o077 != 0 && runtime.GOOS != "windows" {
		t.Fatalf("stderr file: %v, %v", fi, err)
	}
	write := func(text string) {
		if _, err := s.File().WriteString(text); err != nil {
			t.Fatal(err)
		}
	}
	write("a warning\npanic: the key sk-")
	if got, err := s.Take(false); err != nil || string(got) != "a warning\n" {
		t.Errorf("took %q, %v; want the whole line alone", got, err)
	}
	if got, _ := s.Take(false); len(got) != 0 {
		t.Errorf("took %q of a line not yet ended", got)
	}
	write("abc\n")
	if got, _ := s.Take(false); string(got) != "panic: the key sk-abc\n" {
		t.Errorf("took %q", got)
	}
	write("goroutine 1 [running]:")
	if got, _ := s.Take(true); string(got) != "goroutine 1 [running]:" {
		t.Errorf("took %q at the end", got)
	}
	if fi, _ := os.Stat(StderrPath(dir)); fi.Size() != 0 {
		t.Errorf("the file still holds %d bytes once all of it is taken", fi.Size())
	}
	write("after\n")
	if got, _ := s.Take(false); string(got) != "after\n" {
		t.Errorf("took %q after emptying", got)
	}

	// A run that wrote a great deal leaves its end, which has the crash if there was one.
	write(strings.Repeat("noise\n", maxStderrTake/6+100) + "panic: last words\n")
	got, _ := s.Take(true)
	if len(got) > maxStderrTake+200 || !strings.HasSuffix(string(got), "panic: last words\n") || !strings.Contains(string(got), "left out") {
		t.Errorf("took %d bytes ending %q", len(got), got[max(0, len(got)-40):])
	}
}
