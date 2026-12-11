package app_test

import (
	"net/http"
	"net/url"
	"testing"
)

// fh watch opens a Session in the browser with /auth?token=…&to=/sessions/<id>
// (#709): the browser may hold no cookie for this fh yet, since fh watch
// can start fh without a tab. /auth sets the cookie and then shows the
// screen at to. It goes only to a path on this fh: anything else would let
// a link with the token send the browser to another site.
func TestTheLaunchURLCanNameTheScreenToShow(t *testing.T) {
	t.Parallel()
	f := startFh(t, t.TempDir())
	token := f.launchURL().Query().Get("token")

	for to, want := range map[string]string{
		"/sessions/abc12":          "/sessions/abc12",
		"/board/shop/7?ticket=2":   "/board/shop/7?ticket=2",
		"//evil.example/x":         "/",
		"https://evil.example/":    "/",
		"/\\evil.example":          "/",
		"sessions/abc12":           "/",
		"":                         "/",
		"/sessions/abc12#fragment": "/sessions/abc12#fragment",
	} {
		resp := get(t, noRedirectClient(t), f.origin()+"/auth?"+url.Values{"token": {token}, "to": {to}}.Encode())
		if resp.StatusCode != http.StatusSeeOther {
			t.Errorf("to=%q: status %d, want 303", to, resp.StatusCode)
			continue
		}
		if loc := resp.Header.Get("Location"); loc != want {
			t.Errorf("to=%q: redirects to %q, want %q", to, loc, want)
		}
		if len(resp.Cookies()) != 1 {
			t.Errorf("to=%q: got %d cookies, want 1", to, len(resp.Cookies()))
		}
	}
}
