package darwin

import "net/url"

// The app's own page in a Mac's web view: Wails v3.0.0 serves it from its wails: URL
// scheme at wails://localhost/, with the frontend's port under `make dev`
// (internal/assetserver/assetserver_darwin.go in its module). Check it again when Wails
// moves: a wrong address here leaves the window blank.
//
// This file has no build constraint, unlike most of the package, so that its tests run
// on every system.
const pageScheme, pageHost = "wails", "localhost"

// staysInApp says whether a window's page may load address: only the app's own page,
// at any path, so that a reload and a session's own window load (issue 119).
func staysInApp(address string) bool {
	u, err := url.Parse(address)
	return err == nil && u.Scheme == pageScheme && u.Hostname() == pageHost
}
