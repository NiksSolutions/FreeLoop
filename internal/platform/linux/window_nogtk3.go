//go:build linux && !(cgo && gtk3)

package linux

import "unsafe"

// WindowLook does nothing without cgo and the gtk3 tag (window_gtk3.go).
func WindowLook(unsafe.Pointer, bool, float64) {}
