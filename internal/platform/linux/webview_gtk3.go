//go:build linux && cgo && gtk3

package linux

/*
#cgo pkg-config: gtk+-3.0 webkit2gtk-4.1
#include <gtk/gtk.h>
#include <webkit2/webkit2.h>

extern gboolean flMayRecord(char *page, gboolean audio, gboolean video, gboolean display);
extern gboolean flStaysInApp(char *address);

// fl_load_changed stops a load of anything but the app's own page in the window as it
// starts or is redirected, before it commits (issue 119): load-changed is about the
// view's page alone, never a frame in it. And it keeps the address a web view
// committed to: the page it shows, which a load under way does not change until it
// commits.
static void fl_load_changed(WebKitWebView *view, WebKitLoadEvent event, gpointer data) {
	const gchar *uri = webkit_web_view_get_uri(view);
	if ((event == WEBKIT_LOAD_STARTED || event == WEBKIT_LOAD_REDIRECTED) && uri != NULL && !flStaysInApp((char *)uri))
		webkit_web_view_stop_loading(view);
	if (event == WEBKIT_LOAD_COMMITTED)
		g_object_set_data_full(G_OBJECT(view), "freeloop-page", g_strdup(uri), g_free);
}

// fl_load_failed keeps the app's page in its window when a load of anything else ends,
// stopped or failed, where WebKitGTK would put an error page in its place.
static gboolean fl_load_failed(WebKitWebView *view, WebKitLoadEvent event, gchar *uri, GError *error, gpointer data) {
	return uri != NULL && !flStaysInApp(uri);
}

// fl_permission_request answers every request for the microphone, camera or
// screen and ends the signal there, before Wails' own handler, which would allow
// whatever page the window shows. Other requests go on to Wails and to WebKit,
// which deny them.
static gboolean fl_permission_request(WebKitWebView *view, WebKitPermissionRequest *request, gpointer data) {
	if (!WEBKIT_IS_USER_MEDIA_PERMISSION_REQUEST(request))
		return FALSE;
	WebKitUserMediaPermissionRequest *media = WEBKIT_USER_MEDIA_PERMISSION_REQUEST(request);
	if (flMayRecord(g_object_get_data(G_OBJECT(view), "freeloop-page"),
			webkit_user_media_permission_is_for_audio_device(media),
			webkit_user_media_permission_is_for_video_device(media),
			webkit_user_media_permission_is_for_display_device(media)))
		webkit_permission_request_allow(request);
	else
		webkit_permission_request_deny(request);
	return TRUE;
}

// fl_parent_set sees every widget put into another: a web view, the first time,
// gets the media stream and the three handlers above. Wails packs its web view into
// the window before it connects its own handlers and before it loads the page.
static gboolean fl_parent_set(GSignalInvocationHint *hint, guint n, const GValue *values, gpointer data) {
	GObject *object = g_value_get_object(&values[0]);
	if (!WEBKIT_IS_WEB_VIEW(object) || g_object_get_data(object, "freeloop-watched"))
		return TRUE;
	g_object_set_data(object, "freeloop-watched", GINT_TO_POINTER(1));
	webkit_settings_set_enable_media_stream(webkit_web_view_get_settings(WEBKIT_WEB_VIEW(object)), TRUE);
	g_signal_connect(object, "load-changed", G_CALLBACK(fl_load_changed), NULL);
	g_signal_connect(object, "load-failed", G_CALLBACK(fl_load_failed), NULL);
	g_signal_connect(object, "permission-request", G_CALLBACK(fl_permission_request), NULL);
	return TRUE;
}

static void fl_watch_web_views(void) {
	// The class holds the signal; it stays referenced for the app's life.
	g_type_class_ref(GTK_TYPE_WIDGET);
	g_signal_add_emission_hook(g_signal_lookup("parent-set", GTK_TYPE_WIDGET), 0, fl_parent_set, NULL, NULL);
}
*/
import "C"

import "sync"

// The app's Linux build has Wails' gtk3 tag, for GTK 3 and WebKitGTK 4.1, as
// here; webview_nogtk3.go is the rest.

var watching sync.Once

// PrepareWebViews keeps every web view the app makes from then on on the app's own
// page (issue 119, staysInApp), and turns on the microphone for voice input (GUI-050,
// OQ-048) in it, for the app's own page only (mayRecord). It runs before the first
// window opens, on the thread GTK runs on; a WebKitGTK web view reads
// enable-media-stream when its page loads.
func PrepareWebViews() error {
	watching.Do(func() { C.fl_watch_web_views() })
	return nil
}

//export flMayRecord
func flMayRecord(page *C.char, audio, video, display C.gboolean) C.gboolean {
	if mayRecord(C.GoString(page), audio != 0, video != 0, display != 0) {
		return 1
	}
	return 0
}

//export flStaysInApp
func flStaysInApp(address *C.char) C.gboolean {
	if staysInApp(C.GoString(address)) {
		return 1
	}
	return 0
}
