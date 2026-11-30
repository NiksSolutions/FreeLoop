package store

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/FinanceNik/Freeloop/internal/event"
	"github.com/FinanceNik/Freeloop/internal/session"
)

// The test binary doubles as a process that streams events into a session until it
// is killed: writerDirEnv names the data folder, writerSessionEnv the session.
const (
	writerDirEnv     = "FREELOOP_STORE_WRITER_DIR"
	writerSessionEnv = "FREELOOP_STORE_WRITER_SESSION"
)

func TestMain(m *testing.M) {
	if dir := os.Getenv(writerDirEnv); dir != "" {
		os.Exit(appendUntilKilled(dir, os.Getenv(writerSessionEnv)))
	}
	os.Exit(m.Run())
}

// appendUntilKilled appends as a turn streams, text chunks of every size with a
// notice now and then, as fast as it can, and prints each event's seq once Append
// has returned it.
func appendUntilKilled(dir, sid string) int {
	s, err := Open(Options{Dir: dir})
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	ctx := context.Background()
	for i := 0; ; i++ {
		typ, data := event.AgentMessageChunk, text(strings.Repeat("x", i%5000)+" ")
		if i%10 == 9 {
			data, _ = json.Marshal(event.NoticeData{Message: fmt.Sprintf("notice %d", i)})
			typ = event.Notice
		}
		ev, err := s.Append(ctx, sid, typ, data)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			return 1
		}
		fmt.Println(ev.Seq)
	}
}

// SES-002, NFR-REL-001: a process killed while it streams into a transcript loses
// no event Append had returned. Reopened, the transcript holds every one of them in
// order and whole, at most the one being written at the kill beyond them; the
// session's record catches up with it, and the next event follows on.
func TestAKillMidStreamLosesNoAppendedEvent(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	s := openTest(t, dir, nil)
	ses, err := s.CreateSession(ctx, session.Session{Title: "streaming", HarnessID: "builtin"})
	if err != nil {
		t.Fatal(err)
	}
	s.Close()

	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(exe, "-test.run=^$")
	cmd.Env = append(os.Environ(), writerDirEnv+"="+dir, writerSessionEnv+"="+ses.ID)
	var stderr strings.Builder
	cmd.Stderr = &stderr
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	// A writer that hangs is killed too, and the test fails below; one left by a
	// failure here is killed before the folder goes.
	hung := time.AfterFunc(time.Minute, func() { cmd.Process.Kill() })
	defer hung.Stop()
	t.Cleanup(func() { cmd.Process.Kill() })

	lines := bufio.NewReader(stdout)
	var reported int64
	read := func() bool {
		line, err := lines.ReadString('\n')
		if err != nil {
			// A line cut off by the kill is not a report.
			return false
		}
		seq, err := strconv.ParseInt(strings.TrimSpace(line), 10, 64)
		if err != nil || reported != 0 && seq != reported+1 {
			t.Fatalf("the writer reported %q after seq %d", line, reported)
		}
		reported = seq
		return true
	}
	for reported < 500 && read() {
	}
	if reported < 500 {
		cmd.Process.Kill()
		io.Copy(io.Discard, stdout)
		cmd.Wait()
		t.Fatalf("the writer stopped after seq %d: %s", reported, stderr.String())
	}
	if err := cmd.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	// What it printed before it died was appended too.
	for read() {
	}
	cmd.Wait()

	s = openTest(t, dir, nil)
	evs, err := s.Events(ctx, ses.ID, 0)
	if err != nil {
		t.Fatalf("the transcript cannot be read after the kill: %v", err)
	}
	n := int64(len(evs))
	if n < reported || n > reported+1 {
		t.Fatalf("%d events after the kill; %d were appended, and at most one more was being written", n, reported)
	}
	for i, ev := range evs {
		if ev.Seq != int64(i+1) {
			t.Fatalf("event %d has seq %d", i, ev.Seq)
		}
		// A repair puts a notice where a line was lost.
		if ev.Type != event.AgentMessageChunk && !strings.HasPrefix(string(ev.Data), `{"message":"notice `) {
			t.Fatalf("seq %d is not what was written: %s %s", ev.Seq, ev.Type, ev.Data)
		}
	}
	if err := s.Reconcile(ctx, ses.ID); err != nil {
		t.Fatal(err)
	}
	if got, err := s.GetSession(ctx, ses.ID); err != nil || got.LastSeq != n {
		t.Errorf("session after the kill: last seq %d, %v; the transcript ends at %d", got.LastSeq, err, n)
	}
	if ev, err := s.Append(ctx, ses.ID, event.Notice, nil); err != nil || ev.Seq != n+1 {
		t.Errorf("next append = seq %d, %v; want %d", ev.Seq, err, n+1)
	}
}
