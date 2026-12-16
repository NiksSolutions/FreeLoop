//go:build darwin

package darwin

/*
#cgo CFLAGS: -x objective-c -fobjc-arc
#cgo LDFLAGS: -framework AppKit
#import <AppKit/AppKit.h>

// fl_window_look sets a window's opacity, and with glass lets its content run under a
// title bar that is see-through and names nothing, as Apple's own apps do. Called on
// the main thread.
static void fl_window_look(void *ptr, int glass, double opacity) {
	NSWindow *w = (__bridge NSWindow *)ptr;
	w.alphaValue = opacity;
	if (glass) {
		w.styleMask |= NSWindowStyleMaskFullSizeContentView;
		w.titlebarAppearsTransparent = YES;
		w.titleVisibility = NSWindowTitleHidden;
	} else {
		w.styleMask &= ~NSWindowStyleMaskFullSizeContentView;
		w.titlebarAppearsTransparent = NO;
		w.titleVisibility = NSWindowTitleVisible;
	}
}
*/
import "C"

import "unsafe"

// WindowLook gives the window behind window, an NSWindow, its opacity, 0.8 to 1, and
// with glass the content under its buttons (GUI-056). The caller is on the main thread.
func WindowLook(window unsafe.Pointer, glass bool, opacity float64) {
	if window == nil {
		return
	}
	g := 0
	if glass {
		g = 1
	}
	C.fl_window_look(window, C.int(g), C.double(opacity))
}
