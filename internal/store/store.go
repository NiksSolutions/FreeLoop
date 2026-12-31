// Package store persists sessions: SQLite for the index and metadata, one
// append-only JSONL file per session for the transcript (SES-002).
//
// An event is written to its transcript with a single write call before
// OnAppend sees it, so an app crash loses at most the event being written.
// Files are fsynced on a short interval and on Close, which bounds what an OS
// crash or power loss can take.
package store

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	_ "modernc.org/sqlite"

	"github.com/FinanceNik/Freeloop/internal/event"
	"github.com/FinanceNik/Freeloop/internal/session"
)

// ErrNotFound is returned for an unknown session ID.
var ErrNotFound = errors.New("store: session not found")

// Options configures Open.
type Options struct {
	// Dir is the app data directory; the store owns freeloop.db and sessions/ in it.
	Dir string
	// OnAppend, if set, is called with every appended event after it is written
	// and while the session's lock is held, so calls for one session arrive in
	// seq order. It must not block.
	OnAppend func(event.Event)
	// SyncInterval is how long an appended event waits for the fsync at most. Default 200 ms.
	SyncInterval time.Duration
	// Now is the clock; tests replace it. Default time.Now.
	Now func() time.Time
	// Redact, if set, rewrites event data before it is written, to remove
	// known secret values (SEC-004).
	Redact func(json.RawMessage) json.RawMessage
}

// Store is safe for concurrent use.
type Store struct {
	// recentMu keeps two folds of recent usage from counting an event twice.
	recentMu sync.Mutex
	// recentUnread is, by session, the last reason its transcript could not be counted
	// for recent usage, so the log says it once. recentMu guards it.
	recentUnread map[string]string
	// workMu does the same for the folds of commits and their usage (GUI-051).
	workMu sync.Mutex
	// workUnread is, by session, the last reason its transcript could not be folded,
	// so the log says it once and not on every fold. workMu guards it.
	workUnread map[string]string
	// rebuilt says why the database was rebuilt when it opened.
	rebuilt  string
	db       *sql.DB
	dir      string
	onAppend func(event.Event)
	now      func() time.Time
	redact   func(json.RawMessage) json.RawMessage

	mu    sync.Mutex // guards files and indexing
	files map[string]*transcript
	// indexing are sessions IndexAll is catching up from their files; they
	// open when it is done (closing the channel).
	indexing map[string]chan struct{}

	// observer is set by a test: see ObserveReads.
	observer atomic.Pointer[func(string, int64, int)]

	// unsynced holds a value while an appended event may wait for its fsync.
	unsynced chan struct{}

	stop    chan struct{}
	done    chan struct{}
	cancel  context.CancelFunc // stops the background indexing
	indexed sync.WaitGroup

	closeOnce sync.Once
	closeErr  error
}

// Open opens or creates the store in opts.Dir.
func Open(opts Options) (*Store, error) {
	if opts.Dir == "" {
		return nil, errors.New("store: Dir is required")
	}
	if err := os.MkdirAll(filepath.Join(opts.Dir, "sessions"), 0o700); err != nil {
		return nil, fmt.Errorf("store: %w", err)
	}
	db, rebuilt, err := openOrRestore(opts.Dir, filepath.Join(opts.Dir, "freeloop.db"))
	if err != nil {
		return nil, err
	}
	s := &Store{
		rebuilt:  rebuilt,
		db:       db,
		dir:      opts.Dir,
		onAppend: opts.OnAppend,
		now:      opts.Now,
		redact:   opts.Redact,
		files:    map[string]*transcript{},
		indexing: map[string]chan struct{}{},
		unsynced: make(chan struct{}, 1),
		stop:     make(chan struct{}),
		done:     make(chan struct{}),
	}
	if s.now == nil {
		s.now = time.Now
	}
	if err := s.markWorkSince(); err != nil {
		db.Close()
		return nil, err
	}
	interval := opts.SyncInterval
	if interval <= 0 {
		interval = 200 * time.Millisecond
	}
	ctx, cancel := context.WithCancel(context.Background())
	if rebuilt != "" {
		if err := s.rebuildSessions(ctx); err != nil {
			cancel()
			db.Close()
			return nil, err
		}
	}
	go s.syncLoop(interval)
	s.cancel = cancel
	s.indexed.Go(func() {
		s.backupDB(ctx)
		s.IndexAll(ctx)
		s.checkSearch(ctx)
	})
	return s, nil
}

// Rebuilt says why the session list was rebuilt from the transcripts when the
// store opened, or "".
func (s *Store) Rebuilt() string { return s.rebuilt }

// Close fsyncs and closes every open transcript and the database. Once closed, a
// second Close returns what the first did.
func (s *Store) Close() error {
	s.closeOnce.Do(func() { s.closeErr = s.close() })
	return s.closeErr
}

func (s *Store) close() error {
	s.cancel()
	s.indexed.Wait()
	close(s.stop)
	<-s.done
	s.mu.Lock()
	defer s.mu.Unlock()
	var errs []error
	for id, t := range s.files {
		errs = append(errs, t.close())
		delete(s.files, id)
	}
	errs = append(errs, s.db.Close())
	return errors.Join(errs...)
}

// Release fsyncs and closes a session's open transcript file, which the next use
// opens again, so a session that sits idle holds no file descriptor (OQ-053).
func (s *Store) Release(sid string) {
	s.mu.Lock()
	t, ok := s.files[sid]
	delete(s.files, sid)
	s.mu.Unlock()
	if ok {
		if err := t.close(); err != nil {
			log.Printf("store: release session %s: %v", sid, err)
		}
	}
}

// ReleaseUnused releases the open transcripts last read or written before before,
// except those of the sessions keep names, and returns how many it released. A
// session only viewed, exported or counted would otherwise hold its file and its table
// of offsets until quit (OQ-053); the engine calls this on its watch and keeps the
// sessions it runs. keep is called without the store's lock.
func (s *Store) ReleaseUnused(before time.Time, keep func(sid string) bool) int {
	s.mu.Lock()
	var idle []string
	for sid, t := range s.files {
		if t.used.Load() < before.UnixNano() {
			idle = append(idle, sid)
		}
	}
	s.mu.Unlock()
	n := 0
	for _, sid := range idle {
		if keep != nil && keep(sid) {
			continue
		}
		s.mu.Lock()
		t, ok := s.files[sid]
		// Not if it was used since.
		if ok = ok && t.used.Load() < before.UnixNano(); ok {
			delete(s.files, sid)
		}
		s.mu.Unlock()
		if ok {
			if err := t.close(); err != nil {
				log.Printf("store: release session %s: %v", sid, err)
			}
			n++
		}
	}
	return n
}

// IsOpen says whether a session's transcript file is open.
func (s *Store) IsOpen(sid string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, ok := s.files[sid]
	return ok
}

// CreateSession inserts a session record built from tmpl, which supplies
// the title, harness, project root, provider, model and mode, and may supply
// the ID, from session.NewID, that a caller saved before (the queue, SES-025).
func (s *Store) CreateSession(ctx context.Context, tmpl session.Session) (session.Session, error) {
	now := s.now().UTC()
	ses := tmpl
	ses.ID = session.NewID(now)
	if tmpl.ID != "" {
		if !newIDShaped(tmpl.ID) {
			return session.Session{}, fmt.Errorf("store: %q is not a session ID", tmpl.ID)
		}
		ses.ID = tmpl.ID
	}
	ses.Status = session.StatusIdle
	ses.LastSeq = 0
	ses.CreatedAt, ses.UpdatedAt = now, now
	if err := os.MkdirAll(s.sessionDir(ses.ID), 0o700); err != nil {
		return session.Session{}, fmt.Errorf("store: %w", err)
	}
	_, err := s.db.ExecContext(ctx,
		`INSERT INTO sessions (id, title, status, harness_id, project_id, project_root, environment_id, base_commit, branch, provider_id, model, mode, profile_id, external_id, worktree, worktree_branch, parent_id, subagent, optimizer, effort, port_base, workflow, outside, last_seq, created_at, updated_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, 0, ?, ?)`,
		ses.ID, ses.Title, ses.Status, ses.HarnessID, ses.ProjectID, ses.ProjectRoot, ses.EnvironmentID, ses.BaseCommit, ses.Branch,
		ses.ProviderID, ses.Model, ses.Mode, ses.ProfileID, ses.ExternalID, ses.Worktree, ses.WorktreeBranch, ses.ParentID, ses.Subagent, ses.Optimizer, ses.Effort, ses.PortBase, ses.Workflow, ses.Outside, now.UnixMilli(), now.UnixMilli())
	if err != nil {
		return session.Session{}, fmt.Errorf("store: insert session: %w", err)
	}
	s.writeMeta(ses)
	return ses, nil
}

// newIDShaped reports whether id is one session.NewID could have made, so it is safe
// as a folder name.
func newIDShaped(id string) bool {
	rest, ok := strings.CutPrefix(id, "ses_")
	return ok && len(rest) == 26 && strings.Trim(rest, "0123456789abcdefghjkmnpqrstvwxyz") == ""
}

// ListSessions returns the sessions, most recently updated first, without those that show a
// subagent an agent started by itself (HRN-025): there can be thousands of these, and each
// counts with the session it works for. SubagentsAtWork, Children and Subagent return them.
func (s *Store) ListSessions(ctx context.Context) ([]session.Session, error) {
	return s.sessions(ctx, `WHERE subagent = 0 ORDER BY updated_at DESC, id DESC`)
}

// SubagentsAtWork returns the sessions of agents' own subagents (HRN-025) that are not at
// rest, most recently updated first.
func (s *Store) SubagentsAtWork(ctx context.Context) ([]session.Session, error) {
	return s.sessions(ctx, `WHERE subagent = 1 AND status <> ? ORDER BY updated_at DESC, id DESC`, session.StatusIdle)
}

// sessions returns the sessions a query's end selects, in its order.
func (s *Store) sessions(ctx context.Context, which string, args ...any) ([]session.Session, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+sessionColumns+` FROM sessions `+which, args...)
	if err != nil {
		return nil, fmt.Errorf("store: list sessions: %w", err)
	}
	defer rows.Close()
	out := []session.Session{}
	for rows.Next() {
		ses, err := scanSession(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, ses)
	}
	return out, rows.Err()
}

// GetSession returns one session.
func (s *Store) GetSession(ctx context.Context, id string) (session.Session, error) {
	row := s.db.QueryRowContext(ctx,
		`SELECT `+sessionColumns+` FROM sessions WHERE id = ?`, id)
	ses, err := scanSession(row)
	if errors.Is(err, sql.ErrNoRows) {
		return session.Session{}, ErrNotFound
	}
	return ses, err
}

// Children returns the sessions that work for session parent, most recently updated first.
func (s *Store) Children(ctx context.Context, parent string) ([]session.Session, error) {
	return s.sessions(ctx, `WHERE parent_id = ? ORDER BY updated_at DESC, id DESC`, parent)
}

// Subagent returns the session that shows the subagent the agent of session parent knows as
// externalID (HRN-025), or ErrNotFound.
func (s *Store) Subagent(ctx context.Context, parent, externalID string) (session.Session, error) {
	list, err := s.sessions(ctx, `WHERE parent_id = ? AND external_id = ? AND subagent = 1 ORDER BY id LIMIT 1`, parent, externalID)
	if err != nil {
		return session.Session{}, err
	}
	if len(list) == 0 {
		return session.Session{}, ErrNotFound
	}
	return list[0], nil
}

// exists returns ErrNotFound for an unknown session, without reading its whole row.
func (s *Store) exists(ctx context.Context, sid string) error {
	var one int
	err := s.db.QueryRowContext(ctx, `SELECT 1 FROM sessions WHERE id = ?`, sid).Scan(&one)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	return err
}

// Append assigns the next seq to an event, writes it to the session's
// transcript, updates the session record and then calls OnAppend.
func (s *Store) Append(ctx context.Context, sid string, typ event.Type, data json.RawMessage) (event.Event, error) {
	return s.appendAt(ctx, sid, typ, data, time.Time{}, true)
}

// CopyEvents starts an empty session's transcript with events copied from
// another session (SES-009): same seqs, types, data and times, so
// references between them (a rewind's checkpoint) still hold. Model calls
// among them are not counted again in the usage per day, and they are not
// published: they are history, not news for notifications or the
// attention view; a viewer reads them with Events.
func (s *Store) CopyEvents(ctx context.Context, sid string, events []event.Event) error {
	if len(events) == 0 {
		return nil
	}
	if events[0].Seq != 1 {
		return errors.New("store: copied events must start at seq 1")
	}
	if _, err := s.db.ExecContext(ctx, `UPDATE sessions SET copied_seq = ? WHERE id = ? AND last_seq = 0`, events[len(events)-1].Seq, sid); err != nil {
		return err
	}
	for i, ev := range events {
		if ev.Seq != int64(i+1) {
			return fmt.Errorf("store: copied event %d has seq %d", i, ev.Seq)
		}
		if _, err := s.appendAt(ctx, sid, ev.Type, ev.Data, ev.TS, false); err != nil {
			return err
		}
	}
	return nil
}

// appendAt is Append with the event's time given, or now when ts is zero;
// publish says whether OnAppend sees it.
func (s *Store) appendAt(ctx context.Context, sid string, typ event.Type, data json.RawMessage, ts time.Time, publish bool) (event.Event, error) {
	if !typ.Valid() {
		return event.Event{}, fmt.Errorf("store: unknown event type %q", typ)
	}
	if len(bytes.TrimSpace(data)) == 0 {
		data = json.RawMessage(`{}`)
	}
	var compact bytes.Buffer
	if err := json.Compact(&compact, data); err != nil || compact.Bytes()[0] != '{' {
		return event.Event{}, errors.New("store: event data must be a JSON object")
	}
	data = compact.Bytes()
	if s.redact != nil {
		data = s.redact(data)
	}
	t, err := s.lockTranscript(ctx, sid)
	if err != nil {
		return event.Event{}, err
	}
	defer t.mu.Unlock()
	if ts.IsZero() {
		ts = s.now()
	}
	ev := event.Event{V: event.Version, Seq: t.lastSeq + 1, TS: ts.UTC(), SID: sid, Type: typ, Data: data}
	if v := eventCheck(); v != nil {
		if err := v.Validate(ev); err != nil {
			// Only tests set FREELOOP_CHECK_EVENTS: an event the schema does not
			// describe stops them where it is written.
			panic("store: an event does not match schemas/events.json (EXT-002): " + err.Error())
		}
	}
	// Before the event is in the file, so that only what the index misses is read back.
	if !t.search.loaded {
		if err := s.catchUp(context.WithoutCancel(ctx), &t.search, t, sid); err != nil {
			log.Printf("store: search index %s: %v", sid, err)
		}
	}
	if err := t.write(ev); err != nil {
		return event.Event{}, err
	}
	s.syncSoon()
	// Streaming chunks skip the index: last_seq is repaired from the
	// transcript on open, and the UI follows chunks live.
	if !chunk(typ) {
		sets, args := `last_seq = ?, updated_at = ?`, []any{ev.Seq, ev.TS.UnixMilli()}
		for _, f := range sessionFields(typ, data) {
			sets += ", " + f.column + " = ?"
			args = append(args, f.value)
		}
		if typ == event.Error {
			sets += ", last_error_seq = ?"
			args = append(args, ev.Seq)
		}
		// The transcript is the source of truth; a failed index update is
		// repaired from it on the next open, so it does not fail the append.
		s.index(ctx, t, sid, ev, sets, args)
	} else {
		s.index(ctx, t, sid, ev, "", nil)
	}
	if s.onAppend != nil && publish {
		s.onAppend(ev)
	}
	return ev, nil
}

// sessionField is a column of a session's row that an event sets.
type sessionField struct {
	column string
	value  any
}

// sessionFields returns what an event says about its session's row.
func sessionFields(typ event.Type, data []byte) []sessionField {
	var d struct {
		Status        string   `json:"status"`
		CurrentModeID string   `json:"currentModeId"`
		Model         string   `json:"model"`
		ProviderID    string   `json:"providerId"`
		Branch        string   `json:"branch"`
		Title         string   `json:"title"`
		Tags          []string `json:"tags"`
		Folders       []string `json:"folders"`
		Optimizer     string   `json:"optimizer"`
		Workflow      string   `json:"workflow"`
		Effort        string   `json:"effort"`
		Off           bool     `json:"off"`
		Harness       string   `json:"harness"`
		Source        string   `json:"source"`
	}
	json.Unmarshal(data, &d)
	switch {
	case typ == event.SessionStatus && d.Status != "":
		return []sessionField{{"status", d.Status}}
	case typ == event.CurrentModeUpdate && d.CurrentModeID != "":
		return []sessionField{{"mode", d.CurrentModeID}}
	case typ == event.ModelChanged && d.Model != "":
		if d.ProviderID != "" {
			return []sessionField{{"model", d.Model}, {"provider_id", d.ProviderID}}
		}
		return []sessionField{{"model", d.Model}}
	case typ == event.GitState:
		return []sessionField{{"branch", d.Branch}}
	case typ == event.SessionInfoUpdate && d.Title != "":
		return []sessionField{{"title", d.Title}}
	case typ == event.TagsChanged:
		return []sessionField{{"tags", strings.Join(d.Tags, " ")}}
	case typ == event.FoldersChanged:
		return []sessionField{{"folders", encodeFolders(d.Folders)}}
	case typ == event.OptimizerChanged:
		return []sessionField{{"optimizer", d.Optimizer}}
	case typ == event.WorkflowChanged:
		return []sessionField{{"workflow", d.Workflow}}
	case typ == event.EffortChanged:
		return []sessionField{{"effort", d.Effort}}
	case typ == event.CheckChanged:
		return []sessionField{{"check_off", d.Off}}
	case typ == event.ConfigOptionUpdate:
		if m := agentModel(data); m != "" {
			return []sessionField{{"model", m}}
		}
	case typ == event.SessionImported:
		return []sessionField{{"imported_from", d.Harness + ":" + d.Source}}
	}
	return nil
}

// agentModel is the model an external agent says it is on, in its config options'
// model setting, or "": switched through the agent's options, the session's model is
// that one, which also prices its turns (issue 093, PRV-008).
func agentModel(data []byte) string {
	var d struct {
		ConfigOptions []struct {
			Type         string `json:"type"`
			Category     string `json:"category"`
			CurrentValue any    `json:"currentValue"`
		} `json:"configOptions"`
	}
	if json.Unmarshal(data, &d) != nil {
		return ""
	}
	for _, o := range d.ConfigOptions {
		if v, ok := o.CurrentValue.(string); ok && o.Category == "model" && o.Type == "select" {
			return v
		}
	}
	return ""
}

// replaySets is the row update for what events say about their session, the last
// word on each column winning, for events the index may have missed. A status is
// left out: what was running when the app stopped is not running now.
func replaySets(events []event.Event) (sets string, args []any) {
	at := map[string]int{}
	for _, ev := range events {
		fields := sessionFields(ev.Type, ev.Data)
		if ev.Type == event.Error {
			fields = append(fields, sessionField{"last_error_seq", ev.Seq})
		}
		for _, f := range fields {
			if f.column == "status" {
				continue
			}
			if i, seen := at[f.column]; seen {
				args[i] = f.value
				continue
			}
			at[f.column] = len(args)
			args = append(args, f.value)
			if sets != "" {
				sets += ", "
			}
			sets += f.column + " = ?"
		}
	}
	return sets, args
}

func chunk(t event.Type) bool {
	return t == event.AgentMessageChunk || t == event.AgentThoughtChunk || t == event.UserMessageChunk
}

// Events returns a session's events with seq greater than afterSeq, in order.
func (s *Store) Events(ctx context.Context, sid string, afterSeq int64) ([]event.Event, error) {
	return s.EventsLimit(ctx, sid, afterSeq, 0)
}

// EventsLimit is Events with at most limit events, the first ones after afterSeq; a
// limit of 0 or less means all of them. It starts reading near afterSeq and does not
// hold up the session's appends.
func (s *Store) EventsLimit(ctx context.Context, sid string, afterSeq int64, limit int) ([]event.Event, error) {
	if err := s.exists(ctx, sid); err != nil {
		return nil, err
	}
	s.noteRead(sid, afterSeq, limit)
	t, err := s.transcript(ctx, sid)
	if err != nil {
		return nil, err
	}
	return t.read(afterSeq, limit)
}

// TailEvents returns a session's last n events, in order.
func (s *Store) TailEvents(ctx context.Context, sid string, n int) ([]event.Event, error) {
	if err := s.exists(ctx, sid); err != nil {
		return nil, err
	}
	t, err := s.transcript(ctx, sid)
	if err != nil {
		return nil, err
	}
	return t.tail(n)
}

// transcript returns the open transcript for sid, opening and recovering it
// on first use.
func (s *Store) transcript(ctx context.Context, sid string) (*transcript, error) {
	s.mu.Lock()
	for {
		if t, ok := s.files[sid]; ok {
			t.used.Store(time.Now().UnixNano())
			s.mu.Unlock()
			return t, nil
		}
		ch := s.indexing[sid]
		if ch == nil {
			break
		}
		// IndexAll is reading this session's file; wait for it, so the
		// two do not index the same events.
		s.mu.Unlock()
		select {
		case <-ch:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
		s.mu.Lock()
	}
	// Scanning a long transcript takes a while and other sessions must go on
	// meanwhile, so it happens outside the lock. Callers for this session wait above.
	ch := make(chan struct{})
	s.indexing[sid] = ch
	s.mu.Unlock()
	t, err := s.openFile(ctx, sid)
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.indexing, sid)
	close(ch)
	if err != nil {
		return nil, err
	}
	t.used.Store(time.Now().UnixNano())
	s.files[sid] = t
	return t, nil
}

// lockTranscript is transcript with its lock held.
func (s *Store) lockTranscript(ctx context.Context, sid string) (*transcript, error) {
	for {
		t, err := s.transcript(ctx, sid)
		if err != nil {
			return nil, err
		}
		t.mu.Lock()
		if !t.closed {
			return t, nil
		}
		// Released between the lookup and the lock.
		t.mu.Unlock()
	}
}

func (s *Store) openFile(ctx context.Context, sid string) (*transcript, error) {
	ses, err := s.GetSession(ctx, sid)
	if err != nil {
		return nil, err
	}
	t, err := openTranscript(filepath.Join(s.sessionDir(sid), "events.jsonl"))
	if err != nil {
		return nil, err
	}
	if t.lastSeq != ses.LastSeq {
		s.repairRow(ctx, t, sid, ses.LastSeq)
	}
	return t, nil
}

// repairRow brings a session's row up to its transcript, which is ahead of the
// row's last_seq: only streamed chunks as a rule, but also whatever an index
// update that failed, or that the app did not live to make, was to record.
func (s *Store) repairRow(ctx context.Context, t *transcript, sid string, from int64) {
	sets, args := "last_seq = ?", []any{t.lastSeq}
	if t.lastSeq > from {
		events, err := readEvents(t.path, from)
		if err != nil {
			log.Printf("store: repair session %s: %v", sid, err)
		} else if more, moreArgs := replaySets(events); more != "" {
			sets, args = sets+", "+more, append(args, moreArgs...)
		}
	}
	if _, err := s.db.ExecContext(ctx, `UPDATE sessions SET `+sets+` WHERE id = ?`, append(args, sid)...); err != nil {
		log.Printf("store: repair session %s: %v", sid, err)
	}
}

// Reconcile makes a session's row agree with its transcript, for a caller about
// to act on the row. A session that is not there is not an error here.
func (s *Store) Reconcile(ctx context.Context, sid string) error {
	_, err := s.transcript(ctx, sid)
	if errors.Is(err, ErrNotFound) {
		return nil
	}
	return err
}

func (s *Store) sessionDir(sid string) string {
	return filepath.Join(s.dir, "sessions", sid)
}

// syncSoon has the sync loop fsync what was appended.
func (s *Store) syncSoon() {
	select {
	case s.unsynced <- struct{}{}:
	default:
	}
}

// syncLoop fsyncs appended events in one go an interval after the first of them, and
// sleeps while there are none, so an idle app does not wake for it. Close syncs the rest.
func (s *Store) syncLoop(interval time.Duration) {
	defer close(s.done)
	for {
		select {
		case <-s.stop:
			return
		case <-s.unsynced:
		}
		select {
		case <-s.stop:
			return
		case <-time.After(interval):
		}
		s.mu.Lock()
		open := slices.Collect(maps.Values(s.files))
		s.mu.Unlock()
		for _, t := range open {
			if !t.syncIfDirty() {
				s.syncSoon()
			}
		}
	}
}

const sessionColumns = `id, title, status, harness_id, project_id, project_root, environment_id, base_commit, branch, provider_id, model, mode, profile_id, external_id, worktree, worktree_branch, parent_id, tags, optimizer, effort, port_base, last_seq, created_at, updated_at, imported_from, workflow, folders, check_off, subagent, outside`

type scanner interface{ Scan(...any) error }

func scanSession(r scanner) (session.Session, error) {
	var ses session.Session
	var created, updated int64
	var tags, folders string
	var outside int
	if err := r.Scan(&ses.ID, &ses.Title, &ses.Status, &ses.HarnessID, &ses.ProjectID, &ses.ProjectRoot, &ses.EnvironmentID,
		&ses.BaseCommit, &ses.Branch, &ses.ProviderID, &ses.Model, &ses.Mode, &ses.ProfileID, &ses.ExternalID, &ses.Worktree, &ses.WorktreeBranch, &ses.ParentID, &tags, &ses.Optimizer, &ses.Effort, &ses.PortBase, &ses.LastSeq, &created, &updated, &ses.ImportedFrom, &ses.Workflow, &folders, &ses.CheckOff, &ses.Subagent, &outside); err != nil {
		return session.Session{}, err
	}
	ses.Outside = outside > 0
	ses.Tags = strings.Fields(tags)
	ses.Folders = decodeFolders(folders)
	ses.CreatedAt = time.UnixMilli(created).UTC()
	ses.UpdatedAt = time.UnixMilli(updated).UTC()
	return ses, nil
}

var migrations = []string{
	`CREATE TABLE sessions (
		id         TEXT PRIMARY KEY,
		title      TEXT NOT NULL,
		status     TEXT NOT NULL,
		harness_id TEXT NOT NULL,
		last_seq   INTEGER NOT NULL DEFAULT 0,
		created_at INTEGER NOT NULL,
		updated_at INTEGER NOT NULL
	);
	CREATE INDEX sessions_updated_at ON sessions (updated_at DESC);`,
	`ALTER TABLE sessions ADD COLUMN project_root TEXT NOT NULL DEFAULT '';
	ALTER TABLE sessions ADD COLUMN provider_id TEXT NOT NULL DEFAULT '';
	ALTER TABLE sessions ADD COLUMN model TEXT NOT NULL DEFAULT '';
	ALTER TABLE sessions ADD COLUMN mode TEXT NOT NULL DEFAULT 'ask';`,
	`CREATE TABLE projects (
		id           TEXT PRIMARY KEY,
		name         TEXT NOT NULL,
		root         TEXT NOT NULL UNIQUE,
		first_commit TEXT NOT NULL DEFAULT '',
		remote       TEXT NOT NULL DEFAULT '',
		default_env  TEXT NOT NULL DEFAULT '',
		created_at   INTEGER NOT NULL
	);
	ALTER TABLE sessions ADD COLUMN project_id TEXT NOT NULL DEFAULT '';
	ALTER TABLE sessions ADD COLUMN environment_id TEXT NOT NULL DEFAULT '';
	ALTER TABLE sessions ADD COLUMN base_commit TEXT NOT NULL DEFAULT '';
	ALTER TABLE sessions ADD COLUMN branch TEXT NOT NULL DEFAULT '';`,
	`ALTER TABLE sessions ADD COLUMN profile_id TEXT NOT NULL DEFAULT '';
	ALTER TABLE projects ADD COLUMN default_profile TEXT NOT NULL DEFAULT '';`,
	`ALTER TABLE projects ADD COLUMN trusted INTEGER NOT NULL DEFAULT 0;`,
	`ALTER TABLE projects ADD COLUMN muted INTEGER NOT NULL DEFAULT 0;`,
	`ALTER TABLE projects ADD COLUMN disabled_skills TEXT NOT NULL DEFAULT '';`,
	`ALTER TABLE sessions ADD COLUMN external_id TEXT NOT NULL DEFAULT '';`,
	`ALTER TABLE sessions ADD COLUMN worktree TEXT NOT NULL DEFAULT '';
	ALTER TABLE projects ADD COLUMN worktree_default TEXT NOT NULL DEFAULT '';`,
	`CREATE VIRTUAL TABLE search USING fts5(body, session_id UNINDEXED, seq UNINDEXED, kind UNINDEXED, tokenize = 'unicode61 remove_diacritics 2');
	ALTER TABLE sessions ADD COLUMN search_seq INTEGER NOT NULL DEFAULT 0;`,
	// Usage per day (PRV-008) comes from the same pass over the
	// transcripts as the search index, which is rebuilt to fill it.
	`CREATE TABLE usage (
		day         TEXT NOT NULL,
		session_id  TEXT NOT NULL,
		provider_id TEXT NOT NULL,
		model       TEXT NOT NULL,
		input       INTEGER NOT NULL,
		output      INTEGER NOT NULL,
		cache_read  INTEGER NOT NULL,
		cache_write INTEGER NOT NULL,
		calls       INTEGER NOT NULL,
		PRIMARY KEY (day, session_id, provider_id, model)
	);
	ALTER TABLE sessions RENAME COLUMN search_seq TO indexed_seq;
	UPDATE sessions SET indexed_seq = 0;
	DELETE FROM search;`,
	// A worktree session's own branch, apart from the branch git state
	// reports (SES-010). Existing sessions keep the branch last seen.
	`ALTER TABLE sessions ADD COLUMN worktree_branch TEXT NOT NULL DEFAULT '';
	UPDATE sessions SET worktree_branch = branch WHERE worktree != '';`,
	// A fork's transcript starts with events copied from its source
	// (SES-009); usage up to copied_seq was counted there already.
	`ALTER TABLE sessions ADD COLUMN copied_seq INTEGER NOT NULL DEFAULT 0;`,
	// A subagent's parent session (HRN-014).
	`ALTER TABLE sessions ADD COLUMN parent_id TEXT NOT NULL DEFAULT '';`,
	// A session's tags, space separated (SES-013).
	`ALTER TABLE sessions ADD COLUMN tags TEXT NOT NULL DEFAULT '';`,
	// Worktree scripts set in the app, as JSON, and a worktree session's
	// block of ports (SES-016).
	`ALTER TABLE projects ADD COLUMN worktree_scripts TEXT NOT NULL DEFAULT '';
	ALTER TABLE sessions ADD COLUMN port_base INTEGER NOT NULL DEFAULT 0;`,
	// Activity per hour and session (GUI-021), folded from the transcripts
	// up to activity_seq, so existing sessions fill it in when first asked.
	`CREATE TABLE activity (
		day        TEXT NOT NULL,
		hour       INTEGER NOT NULL,
		session_id TEXT NOT NULL,
		kind       TEXT NOT NULL,
		name       TEXT NOT NULL,
		count      INTEGER NOT NULL,
		failures   INTEGER NOT NULL,
		millis     INTEGER NOT NULL,
		PRIMARY KEY (day, hour, session_id, kind, name)
	);
	CREATE INDEX activity_day ON activity (day);
	ALTER TABLE sessions ADD COLUMN activity_seq INTEGER NOT NULL DEFAULT 0;`,
	// A session's token optimizer (HRN-019).
	`ALTER TABLE sessions ADD COLUMN optimizer TEXT NOT NULL DEFAULT '';`,
	// Usage per five minutes, for the graphs of recent hours (GUI-023).
	`CREATE TABLE usage_recent (
		bucket      INTEGER NOT NULL,
		session_id  TEXT NOT NULL,
		provider_id TEXT NOT NULL,
		model       TEXT NOT NULL,
		input       INTEGER NOT NULL,
		output      INTEGER NOT NULL,
		cache_read  INTEGER NOT NULL,
		cache_write INTEGER NOT NULL,
		calls       INTEGER NOT NULL,
		PRIMARY KEY (bucket, session_id, provider_id, model)
	);
	ALTER TABLE sessions ADD COLUMN recent_seq INTEGER NOT NULL DEFAULT 0;`,
	// The effort chosen for a session (PRV-014).
	`ALTER TABLE sessions ADD COLUMN effort TEXT NOT NULL DEFAULT '';`,
	// The agent's session an imported one came from (SES-020).
	`ALTER TABLE sessions ADD COLUMN imported_from TEXT NOT NULL DEFAULT '';`,
	// A session's workflow (WFL-002).
	`ALTER TABLE sessions ADD COLUMN workflow TEXT NOT NULL DEFAULT '';`,
}

// addedColumns are columns that older builds can live with: they name the columns
// they write, and the default fills these. They are no migrations, since a migration
// raises the schema version and a build older than it then refuses the database, so
// going back to one would mean losing it.
var addedColumns = []struct{ table, column, definition string }{
	// Cache writes that last an hour cost more (PRV-008). Earlier calls did not say.
	{"usage", "cache_write_1h", "INTEGER NOT NULL DEFAULT 0"},
	{"usage_recent", "cache_write_1h", "INTEGER NOT NULL DEFAULT 0"},
	// How an external agent counted its usage (PRV-008): turns counted by their total,
	// and turns it reported no tokens for.
	{"usage", "turn_totals", "INTEGER NOT NULL DEFAULT 0"},
	{"usage", "unreported", "INTEGER NOT NULL DEFAULT 0"},
	// How far a session's commits and their usage are folded (GUI-051).
	{"sessions", "work_seq", "INTEGER NOT NULL DEFAULT 0"},
	// The seq of a session's last error event, 0 when not known, so the attention view
	// reads that one event (NFR-PERF-002).
	{"sessions", "last_error_seq", "INTEGER NOT NULL DEFAULT 0"},
	// The folders added to a session (ENV-011), a JSON list, since a path may hold
	// spaces; '' for none. A project's are those remembered for its next sessions.
	{"sessions", "folders", "TEXT NOT NULL DEFAULT ''"},
	{"projects", "folders", "TEXT NOT NULL DEFAULT ''"},
	// The profile and agent a usage row was written under, so a deleted session's spend
	// stays in its profile's budget and its agent's subscription (PRV-016, PRV-017).
	// attributeUsage fills them for rows written without them.
	{"usage", "profile_id", "TEXT NOT NULL DEFAULT ''"},
	{"usage", "harness_id", "TEXT NOT NULL DEFAULT ''"},
	// A session the user switched the project's check off for (HRN-024).
	{"sessions", "check_off", "INTEGER NOT NULL DEFAULT 0"},
	// The project's check set in the app (HRN-024), as JSON; '' for none.
	{"projects", "turn_check", "TEXT NOT NULL DEFAULT ''"},
	// A session that shows a subagent an agent started by itself (HRN-025).
	{"sessions", "subagent", "INTEGER NOT NULL DEFAULT 0"},
	// Whether a session's agent stays outside its environment's sandbox (ENV-012). -1 is a
	// session of a build that did not know: SettleOutside says it of those.
	{"sessions", "outside", "INTEGER NOT NULL DEFAULT -1"},
}

// encodeFolders is a session's added folders as the row keeps them: a JSON list, or
// nothing for none.
func encodeFolders(folders []string) string {
	if len(folders) == 0 {
		return ""
	}
	b, _ := json.Marshal(folders)
	return string(b)
}

// decodeFolders reads what encodeFolders wrote; a value it cannot read is no folders,
// since a folder counts as inside the session and must never come from a guess.
func decodeFolders(s string) []string {
	var out []string
	if s == "" || json.Unmarshal([]byte(s), &out) != nil {
		return []string{}
	}
	return out
}

// attributeUsage gives usage rows written without a profile and agent, before rows
// kept them or by an earlier build since, those of their session. The engine's
// sessions always name their agent, so a row without one is such a row. A session
// deleted before is not there to ask, and its rows stay without: they count in a
// budget for every session and in no profile's or subscription's.
func attributeUsage(db *sql.DB) error {
	if _, err := db.Exec(`UPDATE usage SET (profile_id, harness_id) = (SELECT profile_id, harness_id FROM sessions WHERE id = usage.session_id)
		WHERE harness_id = '' AND session_id IN (SELECT id FROM sessions)`); err != nil {
		return fmt.Errorf("store: attribute usage: %w", err)
	}
	return nil
}

// addColumns adds what addedColumns holds and the database does not.
func addColumns(db *sql.DB) error {
	for _, c := range addedColumns {
		var have int
		if err := db.QueryRow(`SELECT count(*) FROM pragma_table_info(?) WHERE name = ?`, c.table, c.column).Scan(&have); err != nil {
			return fmt.Errorf("store: look for %s.%s: %w", c.table, c.column, err)
		}
		if have > 0 {
			continue
		}
		if _, err := db.Exec(fmt.Sprintf(`ALTER TABLE %s ADD COLUMN %s %s`, c.table, c.column, c.definition)); err != nil {
			return fmt.Errorf("store: add %s.%s: %w", c.table, c.column, err)
		}
	}
	return nil
}

// migrate applies pending migrations, tracked in PRAGMA user_version.
func migrate(db *sql.DB) error {
	var version int
	if err := db.QueryRow(`PRAGMA user_version`).Scan(&version); err != nil {
		return fmt.Errorf("store: read schema version: %w", err)
	}
	if version > len(migrations) {
		return fmt.Errorf("store: database schema version %d is newer than this build (%d)", version, len(migrations))
	}
	for i := version; i < len(migrations); i++ {
		tx, err := db.Begin()
		if err != nil {
			return err
		}
		if _, err := tx.Exec(migrations[i]); err != nil {
			tx.Rollback()
			return fmt.Errorf("store: migration %d: %w", i+1, err)
		}
		if _, err := tx.Exec(fmt.Sprintf(`PRAGMA user_version = %d`, i+1)); err != nil {
			tx.Rollback()
			return err
		}
		if err := tx.Commit(); err != nil {
			return err
		}
	}
	if err := addColumns(db); err != nil {
		return err
	}
	if err := attributeUsage(db); err != nil {
		return err
	}
	// Usage by session, which the Board asks for every few seconds (WFL-015). An index
	// an older build can live with, made outside the migrations as addedColumns are.
	if _, err := db.Exec(`CREATE INDEX IF NOT EXISTS usage_session ON usage (session_id)`); err != nil {
		return fmt.Errorf("store: index usage by session: %w", err)
	}
	if err := addLimitsTable(db); err != nil {
		return err
	}
	return addWorkTables(db)
}

// DeleteSession removes a session's transcript folder and its database row
// (SES-005).
func (s *Store) DeleteSession(ctx context.Context, sid string) error {
	if err := s.exists(ctx, sid); err != nil {
		return err
	}
	s.mu.Lock()
	if t, ok := s.files[sid]; ok {
		t.close()
		delete(s.files, sid)
	}
	s.mu.Unlock()
	if _, err := s.db.ExecContext(ctx, `DELETE FROM sessions WHERE id = ?`, sid); err != nil {
		return fmt.Errorf("store: delete session: %w", err)
	}
	if err := deleteIndex(ctx, s.db, sid); err != nil {
		return fmt.Errorf("store: delete search index: %w", err)
	}
	if _, err := s.db.ExecContext(ctx, `DELETE FROM activity WHERE session_id = ? AND kind = 'asked'`, sid); err != nil {
		return fmt.Errorf("store: delete asked commands: %w", err)
	}
	if err := removeAll(s.sessionDir(sid)); err != nil {
		return fmt.Errorf("store: remove transcript: %w", err)
	}
	return nil
}

// removeAll is os.RemoveAll, tried again for a second. Windows deletes no file
// another handle has open without sharing deletion, and a search indexer, a virus
// scanner or a reader of the transcript may have one open for a moment
// (NFR-XPLAT-003).
func removeAll(dir string) error {
	err := os.RemoveAll(dir)
	for i := 0; err != nil && i < 10; i++ {
		time.Sleep(100 * time.Millisecond)
		err = os.RemoveAll(dir)
	}
	return err
}

// SettleOutside says of the sessions made by a build that knew no container for a sandboxed
// session's agent which of them stay outside it: those of an external agent that have begun
// their conversation, in one of the environments with a sandbox. Those in begun count as
// such too.
func (s *Store) SettleOutside(ctx context.Context, sandboxed []string, builtin string, begun []string) error {
	// A list that is nil would be null to SQL, and so would what is compared with it.
	envs, _ := json.Marshal(append([]string{}, sandboxed...))
	ids, _ := json.Marshal(append([]string{}, begun...))
	_, err := s.db.ExecContext(ctx, `UPDATE sessions SET outside = harness_id <> ?
		AND (external_id <> '' OR id IN (SELECT value FROM json_each(?)))
		AND environment_id IN (SELECT value FROM json_each(?)) WHERE outside = -1`, builtin, string(ids), string(envs))
	if err != nil {
		return fmt.Errorf("store: sessions outside a sandbox: %w", err)
	}
	return nil
}

// SetExternalID records the harness-side ID of a session, for loading it
// again after a restart (SES-003).
func (s *Store) SetExternalID(ctx context.Context, sid, externalID string) error {
	if _, err := s.db.ExecContext(ctx, `UPDATE sessions SET external_id = ? WHERE id = ?`, externalID, sid); err != nil {
		return err
	}
	// Beside the transcript too: without it a rebuilt index would start the agent
	// on a new session under a transcript of the old one.
	ses, err := s.GetSession(ctx, sid)
	if err != nil {
		return err
	}
	s.writeMeta(ses)
	return nil
}

// eventCheck is the schema check `make test` turns on (EXT-002): FREELOOP_CHECK_EVENTS
// names schemas/events.json, and every event every test writes is checked against it.
// The app never sets it.
var eventCheck = sync.OnceValue(func() *event.Validator {
	path := os.Getenv("FREELOOP_CHECK_EVENTS")
	if path == "" {
		return nil
	}
	b, err := os.ReadFile(path)
	if err != nil {
		panic("store: FREELOOP_CHECK_EVENTS: " + err.Error())
	}
	v, err := event.NewValidator(b)
	if err != nil {
		panic("store: FREELOOP_CHECK_EVENTS: " + err.Error())
	}
	return v
})
