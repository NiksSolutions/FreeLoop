package main

import (
	"context"
	"time"
	"unsafe"

	"github.com/FinanceNik/Freeloop/internal/engine"
	"github.com/FinanceNik/Freeloop/internal/environment"
	"github.com/FinanceNik/Freeloop/internal/secrets"
)

// platform is what the system under the app provides: the one place main.go depends
// on which system it is built for (NFR-XPLAT-002). thisPlatform is set in
// platform_mac.go, platform_linux.go and platform_windows.go; each imports its own package under
// internal/platform, and nothing else does.
type platform struct {
	// Keys is the system's keyring, the only place secrets are kept (SEC-004).
	Keys secrets.Store
	// Confiner enforces the native sandbox (ENV-009); nil where there is none yet, and a
	// sandboxed environment then runs nothing and says so.
	Confiner environment.Confiner
	// ProcessStarted and GroupMembers read the process table, for the ledger of
	// process groups (NFR-REL-005).
	ProcessStarted func(pid int) (time.Time, bool)
	GroupMembers   func(pgid int) []int
	// EditorArgv, PDFArgv and FolderArgv are the commands that show a file or a folder,
	// never running it.
	EditorArgv, PDFArgv, FolderArgv func(path string) []string
	// SystemInfo describes the machine for a problem report.
	SystemInfo func() string
	// MenuWords are the system's own names for menu items in a language, where they
	// differ from menuWords (GUI-048).
	MenuWords map[string]map[string]string
	// NoNap keeps the system from slowing the app while hidden, and KeepAwake keeps
	// the computer from sleeping when idle, each until released (GUI-052).
	NoNap, KeepAwake func(reason string) (release func())
	// HideOnClose hides the last window rather than minimising it, while the app has
	// to stay running: a Mac's Dock brings it back.
	HideOnClose bool
	// PageOrigin is the http origin the system's web view gives the app's own page,
	// which its engine calls carry and which is then taken (netguard.RuntimeCallAllowed);
	// empty where the page comes from Wails' wails: URL scheme.
	PageOrigin string
	// PrepareWebViews readies the system's web view for what Wails does not, before
	// the first window opens: on a Mac and on Linux, a window that never leaves the
	// app's own page (issue 119), and on Linux the microphone for voice input
	// (GUI-050). It says what it could not do. Nil where nothing is needed.
	PrepareWebViews func() error
	// WindowLook gives a window, by the system's own handle, glass (on a Mac its
	// content under the window's buttons) and an opacity, 0.8 to 1 (GUI-056). Called
	// on the UI thread. Nil where windows cannot change.
	WindowLook func(native unsafe.Pointer, glass bool, opacity float64)
	// UpdateKind, ApplyUpdate and FinishUpdate replace this copy of the app with a
	// release's file (SET-008): which kind of file, putting it in place, and
	// clearing up once the new copy runs.
	UpdateKind   func() (string, error)
	ApplyUpdate  func(ctx context.Context, file, version, scratch string, run engine.UpdateRunner) ([]string, error)
	FinishUpdate func()
}
