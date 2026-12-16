//go:build !server

package main

import (
	"testing"

	"github.com/wailsapp/wails/v3/pkg/application"
)

// GUI-056: the settings become a window's look: an opacity of 80 to 99 percent, or a
// solid window, and with glass a title bar the content runs under, which a window made
// then starts with.
func TestWindowLook(t *testing.T) {
	for _, c := range []struct {
		glass   bool
		percent int
		want    windowLook
	}{
		{false, 0, windowLook{false, 1}},
		{true, 90, windowLook{true, 0.9}},
		{false, 80, windowLook{false, 0.8}},
		{false, 100, windowLook{false, 1}},
		{true, 79, windowLook{true, 1}},
	} {
		if got := lookOf(c.glass, c.percent); got != c.want {
			t.Errorf("lookOf(%v, %d) = %+v, want %+v", c.glass, c.percent, got, c.want)
		}
	}
	d := &desktop{}
	d.setLook(true, 90)
	if d.look != (windowLook{true, 0.9}) || d.macWindow().TitleBar != application.MacTitleBarHidden {
		t.Errorf("with glass: %+v, %+v", d.look, d.macWindow())
	}
	d.setLook(false, 100)
	if d.macWindow().TitleBar != (application.MacTitleBar{}) {
		t.Errorf("without glass the title bar is %+v", d.macWindow().TitleBar)
	}
}
