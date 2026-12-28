package config

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
)

// LogsDir holds the app's log, which stays on this computer (NFR-PRIV-001).
const LogsDir = "logs"

const maxLogSize = 5 << 20

// LogPath is the current log file.
func LogPath(dir string) string { return filepath.Join(dir, LogsDir, "freeloop.log") }

// OpenLog opens the log for appending, moving an old one aside when it has grown.
func OpenLog(dir string) (*os.File, error) {
	path := LogPath(dir)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, fmt.Errorf("config: %w", err)
	}
	if fi, err := os.Stat(path); err == nil && fi.Size() > maxLogSize {
		os.Rename(path, path+".1")
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return nil, fmt.Errorf("config: %w", err)
	}
	return f, nil
}

// LogFile is the log of an app that may run for weeks: past the size limit it moves
// the file aside and starts another, as a launch would.
type LogFile struct {
	mu   sync.Mutex
	dir  string
	f    *os.File
	size int64
}

// NewLogFile wraps a log OpenLog opened in dir.
func NewLogFile(dir string, f *os.File) *LogFile {
	l := &LogFile{dir: dir, f: f}
	if fi, err := f.Stat(); err == nil {
		l.size = fi.Size()
	}
	return l
}

// Close closes the current file.
func (l *LogFile) Close() error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.f == nil {
		return nil
	}
	err := l.f.Close()
	l.f = nil
	return err
}

func (l *LogFile) Write(b []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.size > maxLogSize || l.f == nil {
		// Windows moves no file that is open, so the old one is closed first
		// (NFR-XPLAT-003). If it cannot move on, the old file is still better
		// than no log.
		if l.f != nil {
			l.f.Close()
		}
		next, err := OpenLog(l.dir)
		if err != nil {
			next, err = os.OpenFile(LogPath(l.dir), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
		}
		if err != nil {
			l.f = nil
			return 0, fmt.Errorf("config: %w", err)
		}
		l.f, l.size = next, 0
	}
	n, err := l.f.Write(b)
	l.size += int64(n)
	return n, err
}

// LogTail returns the last n lines of the log, reaching into the file before the
// current one when the current one holds fewer, oldest first. A missing log is no
// lines. Only the end of each file is read, so a full log costs little.
func LogTail(dir string, n int) ([]string, error) {
	var lines []string
	for _, path := range []string{LogPath(dir), LogPath(dir) + ".1"} {
		if len(lines) >= n {
			break
		}
		got, err := tailLines(path, n-len(lines))
		if err != nil && !os.IsNotExist(err) {
			return nil, fmt.Errorf("config: %w", err)
		}
		lines = append(got, lines...)
	}
	return lines, nil
}

// tailLines returns up to the last n lines of the file at path.
func tailLines(path string, n int) ([]string, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return nil, err
	}
	// Lines of the log are short; 400 bytes a line is plenty, and a longer line
	// is cut at the start of what was read.
	size := min(fi.Size(), int64(n)*400+1)
	buf := make([]byte, size)
	if _, err := f.ReadAt(buf, fi.Size()-size); err != nil && err != io.EOF {
		return nil, err
	}
	text := strings.TrimRight(string(buf), "\n")
	if text == "" {
		return nil, nil
	}
	all := strings.Split(text, "\n")
	if size < fi.Size() && len(all) > 1 {
		all = all[1:] // the first is likely cut
	}
	if len(all) > n {
		all = all[len(all)-n:]
	}
	return all, nil
}

// StderrPath is where the app's standard error goes: a crash's trace, and what
// libraries and the programs the app starts write there. None of it passes the
// app's redaction on the way, so it waits here, readable by the user alone, until
// the app moves it into the log with what it knows to be secret removed: while it
// runs, every few seconds, and a crash's trace at the next start (NFR-SEC-001).
func StderrPath(dir string) string { return filepath.Join(dir, LogsDir, "stderr.txt") }

// maxStderrTake is the most of the file taken at once: a run that wrote more left
// its end, which holds the crash if there was one.
const maxStderrTake = 256 << 10

// Stderr is the file standard error goes to, and how much of it the log has.
type Stderr struct {
	mu    sync.Mutex
	path  string
	f     *os.File
	taken int64
}

// OpenStderr opens the standard error file, keeping what a run before left in it.
func OpenStderr(dir string) (*Stderr, error) {
	path := StderrPath(dir)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, fmt.Errorf("config: %w", err)
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR|os.O_APPEND, 0o600)
	if err != nil {
		return nil, fmt.Errorf("config: %w", err)
	}
	return &Stderr{path: path, f: f}, nil
}

// File is the open file, for standard error to be pointed at.
func (s *Stderr) File() *os.File { return s.f }

// Close closes the file.
func (s *Stderr) Close() error { return s.f.Close() }

// Take returns what was written since the last take, to go into the log: only whole
// lines unless all, so a secret is never cut in two between takes, and all at the
// next start, when nothing writes here any more. Once all of it is taken the file
// is emptied, so it does not grow.
func (s *Stderr) Take(all bool) ([]byte, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	fi, err := s.f.Stat()
	if err != nil {
		return nil, fmt.Errorf("config: %w", err)
	}
	size := fi.Size()
	if size == 0 {
		s.taken = 0
		return nil, nil // emptying it again would write its time to disk at every take
	}
	if size < s.taken {
		s.taken = 0
	}
	from, skipped := s.taken, int64(0)
	if size-from > maxStderrTake {
		skipped = size - maxStderrTake - from
		from = size - maxStderrTake
	}
	buf := make([]byte, size-from)
	n, err := s.f.ReadAt(buf, from)
	if err != nil && err != io.EOF {
		return nil, fmt.Errorf("config: %w", err)
	}
	buf = buf[:n]
	if !all && skipped == 0 {
		end := bytes.LastIndexByte(buf, '\n')
		buf = buf[:end+1]
	}
	s.taken = from + int64(len(buf))
	if s.taken == size {
		// What writes here appends, so emptying it loses only a line written in the
		// moment between the size read above and now. By its name, since Windows
		// opens a file for appending without the right to cut it short.
		if err := os.Truncate(s.path, 0); err == nil {
			s.taken = 0
		}
	}
	if skipped > 0 {
		buf = append([]byte(fmt.Sprintf("(%d bytes written before this left out)\n", skipped)), buf...)
	}
	return buf, nil
}
