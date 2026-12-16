//go:build windows

package windows

import (
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	user32                     = windows.NewLazySystemDLL("user32.dll")
	procGetWindowLongPtrW      = user32.NewProc("GetWindowLongPtrW")
	procSetWindowLongPtrW      = user32.NewProc("SetWindowLongPtrW")
	procSetLayeredWindowAttrib = user32.NewProc("SetLayeredWindowAttributes")
)

const (
	gwlExStyle  = -20
	wsExLayered = 0x00080000
	lwaAlpha    = 0x2
)

// WindowLook gives the window behind window, an HWND, its opacity, 0.8 to 1: a layered
// window below 1, an ordinary one at 1 (GUI-056). Glass is the page's own here.
func WindowLook(window unsafe.Pointer, _ bool, opacity float64) {
	hwnd := uintptr(window)
	if hwnd == 0 {
		return
	}
	index := gwlExStyle
	style, _, _ := procGetWindowLongPtrW.Call(hwnd, uintptr(index))
	if opacity >= 1 {
		procSetWindowLongPtrW.Call(hwnd, uintptr(index), style&^wsExLayered)
		return
	}
	procSetWindowLongPtrW.Call(hwnd, uintptr(index), style|wsExLayered)
	procSetLayeredWindowAttrib.Call(hwnd, 0, uintptr(byte(opacity*255)), lwaAlpha)
}
