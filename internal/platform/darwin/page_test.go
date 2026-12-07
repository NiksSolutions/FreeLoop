package darwin

import "testing"

// Issue 119: a window's page loads only the app's own page; a link it is led to does
// not take its place.
func TestStaysInApp(t *testing.T) {
	for _, c := range []struct {
		address string
		want    bool
	}{
		{"wails://localhost/", true},
		{"wails://localhost/?session=s-1", true}, // a session's own window
		{"wails://localhost:5173/", true},        // make dev
		{"wails://localhost/settings#keys", true},
		// A link an agent wrote, and anything else a window could be led to.
		{"https://example.com/", false},
		{"http://127.0.0.1:34613/away", false},
		{"http://localhost:3000/", false},  // a local server, which the Preview tab shows in a frame
		{"http://wails.localhost/", false}, // the Windows build's page
		{"file:///Users/me/page.html", false},
		{"about:blank", false},
		{"data:text/html,<p>hi", false},
		{"blob:wails://localhost/0b5e", false},
		{"javascript:alert(1)", false},
		{"wails://localhost.example.com/", false},
		{"wails://example.com/", false},
		{"wails:localhost", false},
		{"", false},
		{"%", false},
	} {
		if got := staysInApp(c.address); got != c.want {
			t.Errorf("staysInApp(%q) = %v", c.address, got)
		}
	}
}
