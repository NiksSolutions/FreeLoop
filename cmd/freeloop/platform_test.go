package main

import (
	"runtime"
	"testing"
)

// NFR-XPLAT-003: the engine calls of the window's page are taken from the origin the
// platform names: WebView2's on Windows, none where the page comes from the wails:
// scheme, which needs none.
func TestPageOriginIsThePlatforms(t *testing.T) {
	want := ""
	if runtime.GOOS == "windows" {
		want = "http://wails.localhost"
	}
	if thisPlatform.PageOrigin != want {
		t.Errorf("PageOrigin = %q, want %q", thisPlatform.PageOrigin, want)
	}
}

// Issue 119: on a Mac a window's page leaves the app for a link an agent wrote when it
// is middle-clicked or dropped on the window, unless the web view is given a policy,
// which needs the delegate class of the Wails this app is built with. Windows has no
// way in yet: its page holds the links itself (frontend/src/links.ts).
func TestWindowsAreKeptOnTheAppsPage(t *testing.T) {
	if runtime.GOOS == "darwin" && thisPlatform.PrepareWebViews == nil {
		t.Fatal("no guard for the Mac's web views")
	}
	if thisPlatform.PrepareWebViews == nil {
		t.Skip("no web view guard on " + runtime.GOOS)
	}
	if err := thisPlatform.PrepareWebViews(); err != nil {
		t.Fatal(err)
	}
}
