// Command freeloop is the Wails desktop app: a window over the in-process
// engine.
package main

import (
	"context"
	"errors"
	"github.com/FinanceNik/Freeloop/internal/environment"
	"github.com/FinanceNik/Freeloop/internal/helpermcp"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"

	"github.com/FinanceNik/Freeloop/frontend"
	"github.com/FinanceNik/Freeloop/internal/config"
	"github.com/FinanceNik/Freeloop/internal/engine"
	"github.com/FinanceNik/Freeloop/internal/event"
	"github.com/FinanceNik/Freeloop/internal/netguard"
	"github.com/FinanceNik/Freeloop/internal/rpc"
	"github.com/FinanceNik/Freeloop/internal/secrets"
)

// EventName is the Wails event every persisted session event is emitted on.
const EventName = "freeloop:event"

// ConfigEventName is emitted after config files edited on disk were
// reloaded (SET-001).
const ConfigEventName = "freeloop:config"

// OpenSessionEventName asks the UI to open a session, after a notification
// for it was clicked (GUI-008).
const OpenSessionEventName = "freeloop:open-session"

// OpenHelpEventName asks the UI to show the help, from the Help menu.
const OpenHelpEventName = "freeloop:open-help"

// mainWindowName names the main window; a session's own window (GUI-015)
// is named by sessionWindowName and loads the page with ?session=<id>.
const mainWindowName = "main"

func sessionWindowName(sid string) string { return "session:" + sid }

// FilesDroppedEventName carries the paths dropped onto an element marked
// data-file-drop-target, such as the skills page's drop zone (SKL-005) and a
// session's pane (SES-019), as DroppedFiles.
const FilesDroppedEventName = "freeloop:files-dropped"

// DroppedFiles is a drop's paths, the data-file-drop-target of the element they
// were dropped on and, on a session's pane, its data-session-id.
type DroppedFiles struct {
	Files     []string `json:"files"`
	Target    string   `json:"target"`
	SessionID string   `json:"sessionId"`
}

// TerminalEventName carries the integrated terminals' output (GUI-012).
const TerminalEventName = "freeloop:terminal"

func init() {
	application.RegisterEvent[engine.TerminalOutput](TerminalEventName)
	application.RegisterEvent[event.Event](EventName)
	application.RegisterEvent[engine.ConfigChange](ConfigEventName)
	application.RegisterEvent[string](OpenSessionEventName)
	application.RegisterEvent[string](OpenHelpEventName)
	application.RegisterEvent[DroppedFiles](FilesDroppedEventName)
}

// windowPermissions lets the page open the microphone for dictation (GUI-050)
// without the web view asking on top of the system, which still asks once. The
// page is the app's own, and model output never reaches it as markup. On Linux
// the platform answers first and Wails never sees the request (PrepareWebViews).
var windowPermissions = map[application.PermissionType]application.Permission{
	application.PermissionMicrophone: application.PermissionAllow,
}

// afterUpdateArg is what a copy of the app is started with by the copy it
// replaced (SET-008); afterUpdateWait is how long it waits for that one to quit.
const afterUpdateArg = "--after-update"
const afterUpdateWait = 30 * time.Second

func main() {
	// Inside a sandbox, before anything that needs the data folder (OQ-037).
	if len(os.Args) > 1 && os.Args[1] == environment.SandboxBridgeArg {
		os.Exit(environment.RunSandboxBridge(os.Args[2:]))
	}
	// The app's own MCP server for an external agent's helper tools (HRN-023), which
	// the agent starts with the socket and its session.
	if len(os.Args) > 1 && os.Args[1] == engine.HelperMCPArg {
		os.Exit(helpermcp.Main(os.Args[2:]))
	}
	dataDir, err := config.DataDir(devEnv(config.HomeEnv))
	if err != nil {
		log.Fatal(err)
	}
	if len(os.Args) > 1 && os.Args[1] == "optimizer-hook" {
		runOptimizerHook(os.Args[2:], os.Stdin, os.Stdout)
		return
	}
	// With a command, the binary is the command line for a running app
	// (EXT-004).
	if len(os.Args) > 1 && isCommand(os.Args[1]) {
		os.Exit(runCLI(config.SocketPath(dataDir), os.Args[1:], os.Stdout, os.Stderr))
	}
	logs := startLog(dataDir)
	if names := ignoredDevSwitches(shipped == "1", os.Environ()); len(names) > 0 {
		log.Printf("freeloop: this build ignores the development switches %s", strings.Join(names, ", "))
	}
	lock, err := environment.LockFolder(filepath.Join(dataDir, ".lock"))
	// Started by the copy an update replaced (SET-008), which is still quitting
	// and holds the data folder until it has: wait for it, then clear up after it.
	afterUpdate := slices.Contains(os.Args[1:], afterUpdateArg)
	for end := time.Now().Add(afterUpdateWait); afterUpdate && errors.Is(err, environment.ErrLocked) && time.Now().Before(end); {
		time.Sleep(200 * time.Millisecond)
		lock, err = environment.LockFolder(filepath.Join(dataDir, ".lock"))
	}
	if afterUpdate && err == nil && thisPlatform.FinishUpdate != nil {
		thisPlatform.FinishUpdate()
	}
	if errors.Is(err, environment.ErrLocked) {
		failStartup("FreeLoop is already running with this data folder, and two copies would overwrite each other's work. Switch to the one that is open.")
	} else if err != nil {
		failStartup("FreeLoop could not open its data folder: " + err.Error())
	}
	defer lock.Close()
	// FREELOOP_DEV=1 (set by `make dev`; never read by a shipped build) offers the
	// scripted demo provider.
	// Reloads can happen before the app exists; they wait here.
	configChanges := make(chan engine.ConfigChange, 16)
	notices := make(chan engine.Notice, 64)
	hookProgram, err := os.Executable()
	if err != nil {
		log.Printf("freeloop: external agents get no token optimizer: %v", err)
	}
	keys := secretStore()
	eng, err := engine.Open(engine.Options{
		HookProgram: hookProgram,
		DataDir:     dataDir, Secrets: keys, Confiner: thisPlatform.Confiner, ProcessStarted: thisPlatform.ProcessStarted, GroupMembers: thisPlatform.GroupMembers, EditorArgv: thisPlatform.EditorArgv, PDFArgv: thisPlatform.PDFArgv, FolderArgv: thisPlatform.FolderArgv, SystemInfo: thisPlatform.SystemInfo, UpdateKind: thisPlatform.UpdateKind, ApplyUpdate: thisPlatform.ApplyUpdate, Dev: devEnv("FREELOOP_DEV") == "1", ScriptedVoice: devEnv("FREELOOP_DEV_VOICE") == "scripted",
		// A fake release server for trying the update check (OQ-015).
		ReleaseAPI: devEnv("FREELOOP_RELEASE_API"),
		// A stand-in for the public price list (PRV-018).
		PriceList: devEnv("FREELOOP_DEV_PRICE_LIST"),
		// A stand-in for the GitHub CLI (SES-011, SES-017, SES-018).
		GH: devEnv("FREELOOP_DEV_GH"),
		OnConfigChange: func(c engine.ConfigChange) {
			select {
			case configChanges <- c:
			default: // the UI refreshes everything on any change; one is enough
			}
		},
		OnNotice: func(n engine.Notice) {
			select {
			case notices <- n:
			default: // a burst of notices; the attention view has them all
			}
		},
	})
	if err != nil {
		failStartup("FreeLoop could not open its data. " + startupHint(err) + "\n\n" + err.Error())
	}
	logs.knowSecrets(eng.Redact)
	// On a Mac, quitting ends the process inside app.Run, so nothing deferred here
	// runs: this has to, or a running command outlives the app and goes on changing
	// files while its session shows as idle.
	var once sync.Once
	var closers []func()
	guard := &quitGuard{eng: eng}
	shutdown := func() {
		once.Do(func() {
			done := make(chan struct{})
			go func() {
				for _, c := range closers {
					c()
				}
				eng.Close()
				close(done)
			}()
			select {
			case <-done:
			case <-time.After(shutdownLimit):
				log.Printf("freeloop: quitting after %s with work still stopping", shutdownLimit)
			}
			logs.close()
		})
	}
	defer shutdown()
	// The headless API (EXT-004); the app runs without it when the socket
	// cannot be served, as when another copy has the data folder.
	socket, err := config.PrepareSocketPath(dataDir)
	if err != nil {
		log.Printf("freeloop: headless API: %v", err)
	} else if srv, err := rpc.Listen(eng, socket); err != nil {
		log.Printf("freeloop: headless API: %v", err)
	} else {
		go srv.Serve()
		closers = append(closers, func() { srv.Close() })
		// External agents' sessions reach their helpers through it (HRN-023).
		eng.SetHeadlessSocket(socket)
	}

	// Sessions from the phone (GUI-052): off until turned on in Settings.
	phoneCtx, stopPhone := context.WithCancel(context.Background())
	closers = append(closers, stopPhone)
	ph := startPhone(phoneCtx, eng, dataDir, keys)
	guard.phoneOn = ph.on

	svc := &EngineService{eng: eng, phone: ph, awake: keepAwake(phoneCtx, eng, ph), quitForUpdate: func() {
		// The user chose to update, knowing what it interrupts (InstallUpdate).
		guard.confirmed.Store(true)
		if guard.app != nil {
			guard.app.Quit()
		}
	}}
	desk := newDesktop(eng)
	fit := &screenFit{}
	app := application.New(application.Options{
		Name:        "FreeLoop",
		Description: "Run AI coding agents with your own models, harnesses, skills and environments",
		Services:    append([]application.Service{application.NewService(svc), application.NewService(fit)}, desk.services()...),
		Assets: application.AssetOptions{
			Handler: application.AssetFileServerFS(frontend.Assets()),
			// Engine calls come from the app's own page, never from a page
			// in the preview frame (GUI-020).
			Middleware: func(next http.Handler) http.Handler {
				return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					if r.URL.Path == "/wails/runtime" && !netguard.RuntimeCallAllowed(r.Method, r.Header.Get("Origin"), r.Header.Get("Sec-Fetch-Site"), r.Host, r.Header.Get("x-wails-client-id"), thisPlatform.PageOrigin, servedBuild) {
						log.Printf("refused a runtime call: %s from origin %q to %q", r.Method, r.Header.Get("Origin"), r.Host)
						http.Error(w, "refused", http.StatusForbidden)
						return
					}
					next.ServeHTTP(w, r)
				})
			},
		},
		Mac: application.MacOptions{
			ApplicationShouldTerminateAfterLastWindowClosed: true,
		},
		OnShutdown: shutdown,
		ShouldQuit: func() bool { return guard.shouldQuit() },
	})
	guard.app = app

	svc.app, svc.desk, svc.logPath = app, desk, config.LogPath(dataDir)
	// MCP sign-ins open in the user's browser (MCP-006).
	eng.SetOpenURL(func(u string) error { return app.Browser.OpenURL(u) })

	// The served build has no web view of its own (desktop_server.go).
	if thisPlatform.PrepareWebViews != nil && !servedBuild {
		if err := thisPlatform.PrepareWebViews(); err != nil {
			log.Printf("freeloop: %v", err)
		}
	}
	// Its smallest size is set once it is open, and it fits the screen (screenfit.go).
	win := app.Window.NewWithOptions(application.WebviewWindowOptions{
		Name:   mainWindowName,
		Title:  "FreeLoop",
		Width:  mainWindowSize.width,
		Height: mainWindowSize.height,
		URL:    "/",
		// Only elements marked data-file-drop-target accept drops.
		EnableFileDrop: true,
		Permissions:    windowPermissions,
		// With glass the content runs under the window's buttons from the start; the
		// page gives every window its look as it loads (GUI-056).
		Mac: desk.macWindow(),
	})
	fit.app, fit.win = app, win
	fitOpened(win, mainWindowSize)
	win.OnWindowEvent(events.Common.WindowFilesDropped, func(ev *application.WindowEvent) {
		d := DroppedFiles{Files: ev.Context().DroppedFiles()}
		if t := ev.Context().DropTargetDetails(); t != nil {
			d.Target, d.SessionID = t.Attributes["data-file-drop-target"], t.Attributes["data-session-id"]
		}
		app.Event.Emit(FilesDroppedEventName, d)
	})

	desk.start(app, win)
	guard.watch(win)
	// A hidden window comes back from the Dock (GUI-052).
	app.Event.OnApplicationEvent(events.Mac.ApplicationShouldHandleReopen, func(*application.ApplicationEvent) {
		win.Show()
		win.Focus()
	})

	// Bridge: every event the engine persists goes to the UI. Events that
	// change what needs attention also refresh the dock badge, once per
	// burst.
	stream, unsubscribe := eng.Subscribe()
	defer unsubscribe()
	badge := make(chan struct{}, 1)
	// Sessions left in error show on the badge from launch.
	app.Event.OnApplicationEvent(events.Common.ApplicationStarted, func(*application.ApplicationEvent) {
		select {
		case badge <- struct{}{}:
		default:
		}
	})
	// The terminals' output goes to the UI apart from the events: it is
	// never recorded.
	termOut, unsubscribeTerms := eng.SubscribeTerminals()
	defer unsubscribeTerms()
	go func() {
		for out := range termOut {
			app.Event.Emit(TerminalEventName, out)
		}
	}()
	go func() {
		for ev := range stream {
			app.Event.Emit(EventName, ev)
			switch ev.Type {
			case event.PermissionRequested, event.PermissionDecided, event.SessionStatus:
				select {
				case badge <- struct{}{}:
				default:
				}
			}
		}
	}()
	go func() {
		for range badge {
			time.Sleep(200 * time.Millisecond)
			desk.badge(eng.AttentionCount(context.Background()))
		}
	}()
	// The phone hears of each notice too (GUI-052, issue 029).
	go relayNotices(notices, ph.srv.Notify, desk.notice)
	go func() {
		for c := range configChanges {
			app.Event.Emit(ConfigEventName, c)
		}
	}()

	if err := app.Run(); err != nil {
		log.Fatal(err)
	}
}

// relayNotices hands each notice to the phone and to the desktop. The desktop's can
// wait minutes on the system's permission prompt, so it takes them from a queue of its
// own: the phone's push and the notices after it are not held up behind it, and a
// burst that fills that queue drops notices for the desktop only.
func relayNotices(notices <-chan engine.Notice, phone, desktop func(engine.Notice)) {
	queue := make(chan engine.Notice, 64)
	defer close(queue)
	go func() {
		for n := range queue {
			desktop(n)
		}
	}()
	for n := range notices {
		go phone(n)
		select {
		case queue <- n:
		default: // the attention view has them all
		}
	}
}

// secretStore is one keyring item holding every secret (the login keychain on a Mac, the
// Secret Service on Linux, the Credential Manager on Windows), so a rebuild asks once. A
// development build on scratch data (the app check's served build, memcheck, a hand
// check with FREELOOP_HOME) keeps what it stores in memory with
// FREELOOP_DEV_SECRETS=memory, so it leaves nothing in the keyring and asks it nothing:
// a new build asking for the user's item makes macOS ask the user. A shipped build
// reads no such switch.
func secretStore() secrets.Store {
	if devEnv("FREELOOP_DEV_SECRETS") == "memory" {
		return secrets.NewMemory()
	}
	return secrets.NewVault(thisPlatform.Keys, "freeloop")
}

// shutdownLimit is how long quitting waits for sessions to stop. Each stops its
// commands first, so this is rarely reached; a quit must still always finish.
const shutdownLimit = 8 * time.Second

// logOutput is the app's log: to a file on this computer, with what the app knows to be
// secret removed. Errors from providers and tools can echo a key.
type logOutput struct {
	w      io.Writer
	redact atomic.Value // func(string) string
	// stderr holds standard error until it can be redacted into the log; nil when
	// standard error goes elsewhere.
	stderr *config.Stderr
	stop   chan struct{}
	closed sync.Once
}

// redirectStderr points the process's standard error at a file; a variable for the
// tests, whose own standard error must stay theirs.
var redirectStderr = environment.RedirectStderr

func (l *logOutput) Write(b []byte) (int, error) {
	line := string(b)
	if fn, ok := l.redact.Load().(func(string) string); ok {
		line = fn(line)
	}
	if _, err := io.WriteString(l.w, line); err != nil {
		return 0, err
	}
	return len(b), nil
}

// startLog sends the log to its file. Standard error, where a crash's stack trace
// and what libraries and started programs print go, passes no redaction, so it goes
// to a file of its own until knowSecrets can take it into the log (NFR-SEC-001). A
// development build keeps its terminal for both.
func startLog(dataDir string) *logOutput {
	out := &logOutput{w: os.Stderr, stop: make(chan struct{})}
	f, err := config.OpenLog(dataDir)
	if err != nil {
		log.SetOutput(out)
		log.Printf("freeloop: no log file: %v", err)
		return out
	}
	logFile := config.NewLogFile(dataDir, f)
	out.w = logFile
	var stderrErr error
	if devEnv("FREELOOP_DEV") == "1" {
		out.w = io.MultiWriter(os.Stderr, logFile)
	} else if s, err := config.OpenStderr(dataDir); err != nil {
		stderrErr = err
	} else if err := redirectStderr(s.File()); err != nil {
		s.Close()
		stderrErr = err
	} else {
		out.stderr = s
	}
	log.SetOutput(out)
	if stderrErr != nil {
		log.Printf("freeloop: a crash's trace will not reach the log: %v", stderrErr)
	}
	return out
}

// knowSecrets gives the log the engine's redaction, then takes into it what standard
// error held, with the last run's crash if it crashed, and from then on every few
// seconds what libraries and started programs write there.
func (l *logOutput) knowSecrets(redact func(string) string) {
	l.redact.Store(redact)
	if l.stderr == nil {
		return
	}
	if b, err := l.stderr.Take(true); err == nil && len(b) > 0 {
		log.Printf("freeloop: standard error before this start, with the last run's crash if it crashed:")
		l.Write(b)
	}
	go func() {
		t := time.NewTicker(2 * time.Second)
		defer t.Stop()
		for {
			select {
			case <-l.stop:
				return
			case <-t.C:
				if b, err := l.stderr.Take(false); err == nil && len(b) > 0 {
					l.Write(b)
				}
			}
		}
	}()
}

// close takes the rest of standard error into the log, once its secrets are known,
// and stops taking it.
func (l *logOutput) close() {
	l.closed.Do(func() {
		close(l.stop)
		if l.stderr == nil || l.redact.Load() == nil {
			return
		}
		if b, err := l.stderr.Take(true); err == nil && len(b) > 0 {
			l.Write(b)
		}
	})
}

// startupHint says what the user can do about a data folder that will not open.
func startupHint(err error) string {
	msg := strings.ToLower(err.Error())
	switch {
	case strings.Contains(msg, "newer") || strings.Contains(msg, "version"):
		return "It was last used by a newer version of FreeLoop; install that version. Nothing was changed."
	case strings.Contains(msg, "disk i/o") || strings.Contains(msg, "no space") || strings.Contains(msg, "disk is full"):
		return "The disk may be full. Free up some space and open it again. Nothing was changed."
	case strings.Contains(msg, "read-only") || strings.Contains(msg, "permission denied") || strings.Contains(msg, "not permitted"):
		return "The folder cannot be written to. Check its permissions, or that its disk is not read-only."
	}
	return "Nothing was changed."
}

// failStartup says why the app cannot start and ends it. Launched from Finder, the
// Start menu or a desktop launcher, its standard error goes nowhere, and the app would just seem not to open.
func failStartup(message string) {
	log.Print("freeloop: " + message)
	if servedBuild {
		os.Exit(1)
	}
	app := application.New(application.Options{Name: "FreeLoop"})
	app.Event.OnApplicationEvent(events.Common.ApplicationStarted, func(*application.ApplicationEvent) {
		go func() {
			dialog := app.Dialog.Error()
			dialog.SetTitle("FreeLoop cannot start")
			dialog.SetMessage(message)
			dialog.Show()
			app.Quit()
		}()
	})
	app.Run()
	os.Exit(1)
}
