package environment

import (
	"context"
	"errors"
	"io"
	"os"
	"strings"
	"testing"
	"time"
)

// What a process wrote just before it ended is still there once it has ended. The pipe
// exec's StdoutPipe made was closed by Wait, which ran as the process ended: a spawned
// echo was read as nothing on CI, and an agent's last words could go the same way.
func TestOutputOutlivesTheProcess(t *testing.T) {
	l := newTest(t, nil)
	p, err := l.Spawn(context.Background(), SpawnSpec{Argv: []string{"sh", "-c", "echo last words"}})
	if err != nil {
		t.Fatal(err)
	}
	p.Wait()
	out, err := io.ReadAll(p.Stdout())
	if err != nil || strings.TrimSpace(string(out)) != "last words" {
		t.Fatalf("read %q, %v after the process ended", out, err)
	}
	if err := p.Stdout().Close(); err != nil {
		t.Errorf("closing what closed itself at its end: %v", err)
	}
}

// The pipe closes itself once read to its end, and after the grace for a reader still
// waiting on a pipe something else holds open, so neither keeps it.
func TestOutputLetsGo(t *testing.T) {
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	o := &output{f: r}
	w.WriteString("x")
	w.Close()
	if b, err := io.ReadAll(o); err != nil || string(b) != "x" {
		t.Fatalf("read %q, %v", b, err)
	}
	if err := r.Close(); !errors.Is(err, os.ErrClosed) {
		t.Errorf("the pipe is still open after its end was read: %v", err)
	}
	if n, err := o.Read(make([]byte, 1)); n != 0 || err != io.EOF {
		t.Errorf("a read after the end: %d, %v", n, err)
	}

	r, w, err = os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	o = &output{f: r}
	o.closeAfter(20 * time.Millisecond)
	done := make(chan error, 1)
	go func() {
		_, err := o.Read(make([]byte, 1))
		done <- err
	}()
	select {
	case err := <-done:
		if err == nil {
			t.Error("a read on the closed pipe returned no error")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("a reader still waits on a pipe held open after the grace")
	}
}
