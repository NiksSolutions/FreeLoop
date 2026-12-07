//go:build darwin

package darwin

/*
#cgo CFLAGS: -x objective-c -fobjc-arc
#cgo LDFLAGS: -framework Foundation -framework WebKit
#import <Foundation/Foundation.h>
#import <WebKit/WebKit.h>
#import <objc/runtime.h>

extern int flStaysInApp(char *address);

// fl_decide is the answer a window's web view gets when it asks its navigation delegate
// whether to load something: a frame inside the page goes where it likes (the Preview
// tab's server, a PDF), the page itself only to the app's own (staysInApp), and so does
// a new window, which Wails would not open anyway.
static void fl_decide(id self, SEL cmd, WKWebView *view, WKNavigationAction *action, void (^decide)(WKNavigationActionPolicy)) {
	WKFrameInfo *target = action.targetFrame;
	if (target != nil && !target.isMainFrame) {
		decide(WKNavigationActionPolicyAllow);
		return;
	}
	NSString *address = action.request.URL.absoluteString;
	decide(address != nil && flStaysInApp((char *)address.UTF8String) ? WKNavigationActionPolicyAllow : WKNavigationActionPolicyCancel);
}

// fl_guard_navigation gives the class named fl_decide as its navigation policy: 0 when
// done, 1 when there is no such class, 2 when it has a policy of its own.
static int fl_guard_navigation(const char *name) {
	Class c = objc_getClass(name);
	if (c == Nil)
		return 1;
	SEL decides = @selector(webView:decidePolicyForNavigationAction:decisionHandler:);
	if (class_respondsToSelector(c, @selector(webView:decidePolicyForNavigationAction:preferences:decisionHandler:)))
		return 2;
	return class_addMethod(c, decides, (IMP)fl_decide, "v@:@@@?") ? 0 : 2;
}
*/
import "C"

import (
	"fmt"
	"sync"
	"unsafe"
)

// The class Wails v3.0.0 makes every window's navigation delegate, which has no
// navigation policy of its own (pkg/application/webview_window_darwin.m in its module).
// Check it again when Wails moves: PrepareWebViews fails without it, and the app's
// tests with it.
const wailsDelegate = "WebviewWindowDelegate"

var (
	guarding sync.Once
	guarded  error
)

// PrepareWebViews keeps every window on the app's own page (issue 119): a WKWebView
// whose delegate decides nothing loads whatever the page is led to in its place, a link
// an agent wrote among them when it is middle-clicked, opened from the system's context
// menu or dropped on the window, and the app is gone from its window until it is
// started again. It gives Wails' delegate class a policy before the first window opens,
// as WebKit asks a delegate what it implements once, when the delegate is set.
func PrepareWebViews() error {
	guarding.Do(func() {
		name := C.CString(wailsDelegate)
		defer C.free(unsafe.Pointer(name))
		switch C.fl_guard_navigation(name) {
		case 1:
			guarded = fmt.Errorf("windows may leave the app's page: Wails has no class %s", wailsDelegate)
		case 2:
			guarded = fmt.Errorf("windows may leave the app's page: Wails' %s has a navigation policy of its own", wailsDelegate)
		}
	})
	return guarded
}

//export flStaysInApp
func flStaysInApp(address *C.char) C.int {
	if staysInApp(C.GoString(address)) {
		return 1
	}
	return 0
}
