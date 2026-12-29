package main

import (
	"context"
	"fmt"
	"strings"
	"sync/atomic"

	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"

	"github.com/FinanceNik/Freeloop/internal/engine"
)

// quitGuard asks before quitting would interrupt work (GUI-027). macOS wants the
// answer to "may I quit" at once and the dialog cannot block the main thread, so
// the first answer is no; choosing Quit in the dialog quits again.
type quitGuard struct {
	app       *application.App
	eng       *engine.Engine
	confirmed atomic.Bool
	asking    atomic.Bool
	// phoneOn says the phone server listens (GUI-052): closing the last window then
	// hides it, since quitting would leave the phone with nothing to talk to.
	phoneOn func() bool
}

func (q *quitGuard) shouldQuit() bool {
	if q.confirmed.Load() || q.app == nil {
		return true
	}
	c := q.eng.CheckQuit(context.Background())
	if c.Empty() && c.Runs == 0 {
		return true
	}
	if q.asking.CompareAndSwap(false, true) {
		go q.ask(c)
	}
	return false
}

func (q *quitGuard) ask(c engine.QuitCheck) {
	dialog := q.app.Dialog.Question().SetTitle("Quit FreeLoop?").SetMessage(quitMessage(c))
	quit := dialog.AddButton("Quit")
	quit.OnClick(func() {
		q.confirmed.Store(true)
		q.app.Quit()
	})
	keep := dialog.AddButton("Keep running")
	keep.OnClick(func() { q.asking.Store(false) })
	dialog.SetDefaultButton(keep).SetCancelButton(keep).Show()
}

// watch holds the main window open while the question stands: closing the last
// window quits the app, and answering "keep running" with no window left would
// leave sessions running with nothing to show them.
func (q *quitGuard) watch(win *application.WebviewWindow) {
	win.RegisterHook(events.Common.WindowClosing, func(e *application.WindowEvent) {
		last := len(q.app.Window.GetAll()) == 1
		if last && !q.confirmed.Load() && q.phoneOn != nil && q.phoneOn() {
			e.Cancel()
			if thisPlatform.HideOnClose {
				win.Hide()
			} else {
				win.Minimise()
			}
			return
		}
		if last && !q.shouldQuit() {
			e.Cancel()
		}
	})
}

// quitMessage says what would be interrupted, and what would not go on.
func quitMessage(c engine.QuitCheck) string {
	count := func(n int, one string) string {
		if n == 1 {
			return "1 " + one
		}
		return fmt.Sprintf("%d %ss", n, one)
	}
	var parts []string
	if c.Working > 0 {
		parts = append(parts, count(c.Working, "session")+" still working")
	}
	if c.Waiting > 0 {
		parts = append(parts, count(c.Waiting, "approval")+" unanswered")
	}
	var say []string
	if len(parts) > 0 {
		say = append(say, strings.Join(parts, " and ")+". Quitting stops them; you can continue each session when you open the app again.")
	}
	switch {
	case c.Runs == 1:
		say = append(say, "1 AFK run is waiting to go on. It cannot while FreeLoop is closed; it goes on by itself when you open the app again.")
	case c.Runs > 1:
		say = append(say, fmt.Sprintf("%d AFK runs are waiting to go on. They cannot while FreeLoop is closed; they go on by themselves when you open the app again.", c.Runs))
	}
	return strings.Join(say, " ")
}
