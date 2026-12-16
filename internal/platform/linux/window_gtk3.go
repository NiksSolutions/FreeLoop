//go:build linux && cgo && gtk3

package linux

/*
#cgo pkg-config: gtk+-3.0
#include <gtk/gtk.h>
*/
import "C"

import "unsafe"

// WindowLook gives the window behind window, a GtkWindow, its opacity, 0.8 to 1, which
// shows only under a compositing window manager (GUI-056). Glass is the page's own here.
// The caller is on GTK's thread.
func WindowLook(window unsafe.Pointer, _ bool, opacity float64) {
	if window == nil {
		return
	}
	C.gtk_widget_set_opacity((*C.GtkWidget)(window), C.double(opacity))
}
