package environment

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"runtime"
	"sync"
	"sync/atomic"
	"time"
)

// SpawnSpec starts a long-running process that talks over its stdin and
// stdout: an MCP server or an ACP agent (MCP-001, HRN-005). Like Exec it
// gets only the base environment plus the environment's variables and Env
// (SEC-008), and runs in its own process group.
type SpawnSpec struct {
	Argv []string
	Cwd  string
	// Env holds whatever the login shell's startup files set, PATH aside.
	Env map[string]string
	// LoginShell runs Argv through the environment's shell, which becomes
	// the program, so commands such as npx resolve on the user's login
	// PATH while the arguments stay exactly as given (shellStart).
	LoginShell bool
	// PathFirst is a folder put first on PATH, after the login shell set it:
	// the Node.js the app downloaded for an agent (HRN-022). On this computer
	// only; a container has its own.
	PathFirst string
	// Lines, if set, is called with each line the process writes to stderr. One that it
	// returns false for is Stderr's.
	Lines func(line string) bool
}

// Process is a spawned process.
type Process interface {
	Stdin() io.WriteCloser
	Stdout() io.ReadCloser
	// Stderr returns the last bytes the process wrote to stderr.
	Stderr() string
	// Wait blocks until the process exits.
	Wait() error
	// Kill ends the process and everything it started.
	Kill()
}

// Spawner is implemented by environments that can start processes with
// pipes; the local environment is one.
type Spawner interface {
	Spawn(ctx context.Context, spec SpawnSpec) (Process, error)
}

// stderrWait bounds waiting for a process that outlives what it was doing.
const stderrWait = time.Second

// StderrAfterExit returns what a process wrote to stderr, for saying why it stopped.
// Seeing its stdout close is not enough to read that yet, since stderr is copied
// separately and is complete only once the process has been waited for.
func StderrAfterExit(p Process) string {
	done := make(chan struct{})
	go func() {
		p.Wait()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(stderrWait):
	}
	return p.Stderr()
}

type proc struct {
	cmd    *exec.Cmd
	stdin  io.WriteCloser
	stdout io.ReadCloser
	stderr *tail
	err    error
	done   chan struct{}
}

func (p *proc) Stdin() io.WriteCloser { return p.stdin }
func (p *proc) Stdout() io.ReadCloser { return p.stdout }
func (p *proc) Stderr() string        { return p.stderr.String() }
func (p *proc) Kill()                 { killProcessGroup(p.cmd) }
func (p *proc) Wait() error {
	<-p.done
	return p.err
}

// Spawn starts spec. Cancelling ctx kills the process group.
func (l *Local) Spawn(ctx context.Context, spec SpawnSpec) (Process, error) {
	if len(spec.Argv) == 0 || spec.Argv[0] == "" {
		return nil, errors.New("environment: no command to start")
	}
	argv, env, script := spec.Argv, spec.Env, ""
	if spec.LoginShell {
		script, env = envAgain(spec.Env)
		if spec.PathFirst != "" {
			script += PathFirst(spec.PathFirst)
		}
	}
	var shellVars map[string]string
	if spec.LoginShell || needsShell(argv[0]) {
		var err error
		if argv, shellVars, err = shellStart(runtime.GOOS, l.shell, script, argv, spec.Env); err != nil {
			return nil, err
		}
	}
	cmd := exec.Command(argv[0], argv[1:]...)
	cmd.Dir = l.root
	if spec.Cwd != "" {
		cmd.Dir = l.Resolve(spec.Cwd)
	}
	cmd.Env = l.environ(l.env, env, shellVars)
	if spec.PathFirst != "" && !spec.LoginShell {
		cmd.Env = pathFirstEnv(cmd.Env, spec.PathFirst)
	}
	setProcessGroup(cmd)
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	r, w, err := os.Pipe()
	if err != nil {
		stdin.Close()
		return nil, err
	}
	stdout := &output{f: r}
	cmd.Stdout = w
	p := &proc{cmd: cmd, stdin: stdin, stdout: stdout, stderr: &tail{limit: 4096}, done: make(chan struct{})}
	cmd.Stderr = p.stderr
	if spec.Lines != nil {
		cmd.Stderr = &lines{take: spec.Lines, rest: p.stderr}
	}
	err = cmd.Start()
	// The process has its own copy of the pipe's end; once it and what it started
	// close theirs, the reader sees the end.
	w.Close()
	if err != nil {
		stdout.Close()
		return nil, fmt.Errorf("environment: start %s: %w", spec.Argv[0], startHint(err))
	}
	if err := joinGroup(cmd); err != nil {
		killProcessGroup(cmd)
		cmd.Wait()
		return nil, fmt.Errorf("environment: start %s: %w", spec.Argv[0], err)
	}
	started := track(cmd.Process.Pid, cmd.Path)
	go func() {
		p.err = cmd.Wait()
		// An agent or server that ended leaves nothing of its own running behind it
		// (NFR-REL-005).
		stopGroup(cmd.Process.Pid)
		untrack(cmd.Process.Pid, started)
		close(p.done)
		stdout.closeAfter(outputGrace)
	}()
	go func() {
		select {
		case <-ctx.Done():
			killProcessGroup(cmd)
		case <-p.done:
		}
	}()
	return p, nil
}

// outputGrace is how long a process's stdout stays open after the process ended, for
// what it wrote last to be read.
var outputGrace = 10 * time.Second

// output is a spawned process's stdout, on a pipe of its own. The one exec's
// StdoutPipe makes is closed by Wait, which runs as soon as the process ends, so
// what a process wrote just before it ended could be lost unread: a spawned echo was
// read as nothing on CI. This one closes once read to its end, when its reader closes
// it, or outputGrace after the process ended, for a reader that stopped reading or a
// pipe something the process started outside its group still holds.
type output struct {
	f    *os.File
	end  atomic.Bool
	once sync.Once
}

func (o *output) Read(b []byte) (int, error) {
	if o.end.Load() {
		return 0, io.EOF
	}
	n, err := o.f.Read(b)
	if err == io.EOF {
		o.end.Store(true)
		o.Close()
	}
	return n, err
}

// Close closes the pipe; closing it again, or after it closed itself, does nothing.
func (o *output) Close() error {
	var err error
	o.once.Do(func() { err = o.f.Close() })
	return err
}

// closeAfter closes the pipe after d, unless it is closed by then.
func (o *output) closeAfter(d time.Duration) {
	time.AfterFunc(d, func() { o.Close() })
}

// lines hands take each line written to it, and rest what take does not want.
type lines struct {
	take func(line string) bool
	rest io.Writer
	buf  []byte
}

// longestLine is more than one with a path can have.
const longestLine = 1 << 20

func (l *lines) Write(b []byte) (int, error) {
	l.buf = append(l.buf, b...)
	for {
		i := bytes.IndexByte(l.buf, '\n')
		if i < 0 {
			break
		}
		if !l.take(string(l.buf[:i])) {
			l.rest.Write(l.buf[:i+1])
		}
		l.buf = l.buf[i+1:]
	}
	if len(l.buf) > longestLine {
		l.rest.Write(l.buf)
		l.buf = nil
	}
	return len(b), nil
}

// tail keeps the last limit bytes written to it.
type tail struct {
	mu    sync.Mutex
	buf   []byte
	limit int
}

func (t *tail) Write(b []byte) (int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.buf = append(t.buf, b...)
	if over := len(t.buf) - t.limit; over > 0 {
		t.buf = t.buf[over:]
	}
	return len(b), nil
}

func (t *tail) String() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return string(t.buf)
}
