package main

import (
	"context"
	"sync"

	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"
)

// A window opens at its size where the screen has room for it, and smaller and
// centred where it has not, on every system (NFR-XPLAT-003). Wails centres a window
// without making it fit, so on a 1024×768 display the main window opened larger than
// the screen, its title bar above the top edge and its bottom behind the taskbar, and
// could be neither moved nor closed with the mouse; a 1920×1080 laptop at 150 % has
// no more room. The app saves no window places between runs, so there is nothing
// restored to bring inside the screen.

// windowSize is a window's size and its smallest, in the screen's points.
type windowSize struct{ width, height, minWidth, minHeight int }

var (
	mainWindowSize    = windowSize{width: 1200, height: 780, minWidth: 720, minHeight: 480}
	sessionWindowSize = windowSize{width: 900, height: 760, minWidth: 520, minHeight: 400}
)

// windowMargin is the room left on each side of a window made smaller to fit.
const windowMargin = 24

// fitted is s as a window opens in work, a screen's work area: as it is where it
// fits, else as large as fits with windowMargin on each side. Its smallest is no
// larger than that either, on a screen too small for it.
func fitted(s windowSize, work application.Rect) windowSize {
	if work.Width <= 0 || work.Height <= 0 {
		return s
	}
	room := func(n int) int { return max(n-2*windowMargin, n/2) }
	if s.width > work.Width || s.height > work.Height {
		s.width, s.height = min(s.width, room(work.Width)), min(s.height, room(work.Height))
	}
	s.minWidth, s.minHeight = min(s.minWidth, s.width, room(work.Width)), min(s.minHeight, s.height, room(work.Height))
	return s
}

// screenFit sizes the main window for the primary screen before it opens. Wails starts
// the services after it has read the screens and before it opens the windows, but
// only on Windows has it read them by then; elsewhere fitOpened makes it fit.
//
// The window is made without its smallest size, which fitOpened sets: before a window
// is open, Wails' SetSize also sets the smallest size there is one, and that both
// waits on the main thread, which is busy starting the services, and takes the window
// for 0×0, so it would open at its smallest.
type screenFit struct {
	app *application.App
	win *application.WebviewWindow
}

func (f *screenFit) ServiceStartup(context.Context, application.ServiceOptions) error {
	if f.app == nil || f.win == nil {
		return nil
	}
	if screen := f.app.Screen.GetPrimary(); screen != nil {
		s := fitted(mainWindowSize, screen.WorkArea)
		f.win.SetSize(s.width, s.height)
	}
	return nil
}

// fitOpened gives win, asked to open at size, its smallest size once its page has
// loaded, and makes it fit the screen it opened on: on macOS and Linux, which open the
// main window before the app knows the screens, and for a window that opened on
// another screen than the one it was sized for. Only a window larger than that
// screen's work area changes size.
func fitOpened(win *application.WebviewWindow, size windowSize) {
	var once sync.Once
	win.OnWindowEvent(events.Common.WindowRuntimeReady, func(*application.WindowEvent) {
		once.Do(func() {
			w, h := win.Size()
			s := windowSize{w, h, size.minWidth, size.minHeight}
			if screen, err := win.GetScreen(); err == nil && screen != nil && !win.IsMaximised() && !win.IsFullscreen() {
				s = fitted(s, screen.WorkArea)
			}
			win.SetMinSize(s.minWidth, s.minHeight)
			if s.width != w || s.height != h {
				win.SetSize(s.width, s.height)
				win.Center()
			}
		})
	})
}
