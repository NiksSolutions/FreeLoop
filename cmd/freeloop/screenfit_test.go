package main

import (
	"testing"

	"github.com/wailsapp/wails/v3/pkg/application"
)

// NFR-XPLAT-003: a window opens no larger than the screen's work area, with a margin
// when it had to be made smaller, and as it is where it fits. Found on Windows, where
// on a 1024×768 display the main window's title bar was above the top edge.
func TestAWindowFitsTheScreen(t *testing.T) {
	area := func(w, h int) application.Rect { return application.Rect{X: 0, Y: 0, Width: w, Height: h} }
	for _, c := range []struct {
		name string
		size windowSize
		work application.Rect
		want windowSize
	}{
		{"a large screen", mainWindowSize, area(2560, 1400), mainWindowSize},
		{"just room", mainWindowSize, area(1200, 780), mainWindowSize},
		// 1024×768 with Windows' taskbar.
		{"1024×768", mainWindowSize, area(1024, 720), windowSize{976, 672, 720, 480}},
		// 1920×1080 at 150 %.
		{"a laptop at 150 %", mainWindowSize, area(1280, 672), windowSize{1200, 624, 720, 480}},
		{"too narrow only", mainWindowSize, area(1100, 1000), windowSize{1052, 780, 720, 480}},
		{"a session window", sessionWindowSize, area(1024, 720), windowSize{900, 672, 520, 400}},
		// Smaller than the window's smallest: that is lowered too.
		{"800×600", mainWindowSize, area(800, 552), windowSize{752, 504, 720, 480}},
		{"640×480", mainWindowSize, area(640, 440), windowSize{592, 392, 592, 392}},
		// A window already made smaller keeps its size, and its smallest follows it.
		{"already fitted", windowSize{592, 392, 720, 480}, area(640, 440), windowSize{592, 392, 592, 392}},
		// A screen the system did not describe changes nothing.
		{"no work area", mainWindowSize, area(0, 0), mainWindowSize},
	} {
		if got := fitted(c.size, c.work); got != c.want {
			t.Errorf("%s: fitted(%+v, %+v) = %+v, want %+v", c.name, c.size, c.work, got, c.want)
		}
	}
}
