package engine

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"path/filepath"
	goruntime "runtime"
	"slices"
	"sync"
	"time"

	"github.com/FinanceNik/Freeloop/internal/config"
	"github.com/FinanceNik/Freeloop/internal/environment"
)

// Installing an optimizer from inside the app (HRN-019): the build a built-in one
// names, at a pinned version and checksum, into the app's own caches. Nothing goes
// on the user's PATH or anywhere another program looks, and only sessions that
// choose it use it. It runs only on the user's asking; local-only mode refuses it.

const (
	maxToolDownload = 100 << 20
	toolDownloadFor = 2 * time.Minute
)

// toolsDir holds what the app downloaded. A sandboxed command can read it, to run
// it, and cannot write it.
func (e *Engine) toolsDir() string {
	return e.appCache("tools")
}

// downloadedProgram is where an optimizer's download goes.
func (e *Engine) downloadedProgram(o config.Optimizer) string {
	if o.Download == nil {
		return ""
	}
	return filepath.Join(e.toolsDir(), o.ID+"-"+o.Download.Version, exeName(goruntime.GOOS, o.Program))
}

// findProgram finds an optimizer's program: on the PATH commands see, else what
// the app downloaded for it.
func (e *Engine) findProgram(ctx context.Context, env environment.Environment, o config.Optimizer) string {
	if p := locateProgram(ctx, env, o.Program); p != "" {
		return p
	}
	if env.Kind() == environment.KindDocker {
		return ""
	}
	if p := e.downloadedProgram(o); p != "" && environment.IsFile(p) {
		return p
	}
	return ""
}

// InstallOptimizer downloads an optimizer's program, checks it and keeps it.
func (e *Engine) InstallOptimizer(ctx context.Context, id string) (OptimizerStatus, error) {
	o, ok := e.findOptimizer(id)
	if !ok {
		return OptimizerStatus{}, fmt.Errorf("no token optimizer %q", id)
	}
	if o.Download == nil {
		return OptimizerStatus{}, fmt.Errorf("FreeLoop cannot install %s; install it with: %s", o.Name, o.Install)
	}
	asset, ok := o.Download.Assets[config.AssetKey()]
	if !ok {
		return OptimizerStatus{}, fmt.Errorf("%s has no build FreeLoop can install for this system (%s); install it yourself if it has one", o.Name, config.AssetKey())
	}
	ctx, cancel := context.WithTimeout(ctx, toolDownloadFor)
	defer cancel()
	archive, err := fetchTool(ctx, asset.URL)
	if err != nil {
		return OptimizerStatus{}, fmt.Errorf("download %s: %w", o.Name, err)
	}
	sum := sha256.Sum256(archive)
	if hex.EncodeToString(sum[:]) != asset.SHA256 {
		return OptimizerStatus{}, fmt.Errorf("the download of %s is not the build FreeLoop knows, so it was not kept", o.Name)
	}
	program, err := programFromArchive(archive, exeName(goruntime.GOOS, o.Program))
	if err != nil {
		return OptimizerStatus{}, fmt.Errorf("unpack %s: %w", o.Name, err)
	}
	if err := environment.InstallTool(e.downloadedProgram(o), program); err != nil {
		return OptimizerStatus{}, err
	}
	for _, st := range e.ListOptimizers(ctx) {
		if st.ID == id {
			return st, nil
		}
	}
	return OptimizerStatus{}, errors.New("it was installed but is no longer listed")
}

// RemoveOptimizer deletes what the app downloaded for an optimizer.
func (e *Engine) RemoveOptimizer(ctx context.Context, id string) error {
	o, ok := e.findOptimizer(id)
	if !ok || o.Download == nil {
		return fmt.Errorf("FreeLoop did not install %q", id)
	}
	return environment.RemoveCache(filepath.Dir(e.downloadedProgram(o)))
}

func fetchTool(ctx context.Context, url string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("the server answered %s", resp.Status)
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, maxToolDownload+1))
	if err != nil {
		return nil, err
	}
	if len(b) > maxToolDownload {
		return nil, errors.New("it is larger than expected")
	}
	return b, nil
}

// background is a download the user asked for, one at a time, which quitting the app or
// the user stops; its state is under mu.
type background struct {
	ctx   context.Context
	close context.CancelFunc

	mu       sync.Mutex
	fetching context.CancelFunc
	received int64
	failed   string
}

func newBackground() background {
	ctx, cancel := context.WithCancel(context.Background())
	return background{ctx: ctx, close: cancel}
}

// start runs fetch unless it goes on already, and keeps why it failed.
func (b *background) start(e *Engine, what string, fetch func(context.Context) error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.fetching != nil {
		return
	}
	ctx, cancel := context.WithCancel(b.ctx)
	b.fetching, b.received, b.failed = cancel, 0, ""
	go e.safely(what, func() {
		defer cancel()
		err := fetch(ctx)
		b.mu.Lock()
		defer b.mu.Unlock()
		b.fetching = nil
		if err != nil && ctx.Err() == nil {
			b.failed = err.Error()
		}
	})
}

// got says how much arrived.
func (b *background) got(n int64) {
	b.mu.Lock()
	b.received = n
	b.mu.Unlock()
}

// stop stops it; what arrived is thrown away.
func (b *background) stop() {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.fetching != nil {
		b.fetching()
	}
}

// saveFrom saves what url serves to file, checked against size (0 for unknown) and
// sha as it arrives (environment.SaveDownload); what names the download in errors,
// and got, when not nil, hears how much arrived. A file that is not the one pinned
// fails with environment.ErrNotPinned, which each caller words for its download.
func saveFrom(ctx context.Context, client *http.Client, url, file string, size int64, sha, what string, got func(int64)) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return err
	}
	resp, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("download %s: %w", what, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("download %s: the server answered %s", what, resp.Status)
	}
	return environment.SaveDownload(file, resp.Body, size, sha, got)
}

// programFromArchive returns the file named program from an archive.
func programFromArchive(archive []byte, program string) ([]byte, error) {
	files, err := archiveFiles(archive, []string{program}, program)
	if err != nil {
		return nil, err
	}
	i := slices.IndexFunc(files, func(f environment.ToolFile) bool { return f.Link == "" })
	return files[i].Data, nil
}
