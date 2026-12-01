package app_test

import (
	"errors"
	"net/http"
	"sync"
	"testing"
)

// opener stands in for the system's way to open a link.
type opener struct {
	mu   sync.Mutex
	urls []string
	err  error
}

func (o *opener) open(url string) error {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.urls = append(o.urls, url)
	return o.err
}

func (o *opener) opened() []string {
	o.mu.Lock()
	defer o.mu.Unlock()
	return append([]string(nil), o.urls...)
}

// startWithOpener starts fh the way cmd/fh does: with a way to open links
// for fh's own window.
func startWithOpener(t *testing.T, o *opener) *fh {
	t.Helper()
	opts := appOptions(t.TempDir())
	opts.OpenExternal = o.open
	return startFhWith(t, opts)
}

func TestFhOpensWebAndVSCodeFileLinksForItsWindow(t *testing.T) {
	t.Parallel()
	o := &opener{}
	f := startWithOpener(t, o)
	c := f.authorisedClient()

	links := []string{
		"https://github.com/example/repo/pull/7",
		"http://example.com/docs",
		"vscode://file/tmp/repo/main.go:12",
	}
	for _, link := range links {
		if status, body := f.post(c, "/api/open-external", map[string]any{"url": link}); status != http.StatusNoContent {
			t.Errorf("open %q: status %d (%v), want 204", link, status, body)
		}
	}
	got := o.opened()
	if len(got) != len(links) {
		t.Fatalf("opened %v, want %v", got, links)
	}
	for i, link := range links {
		if got[i] != link {
			t.Errorf("opened %q, want %q", got[i], link)
		}
	}
}

// The URL goes to the system's `open`, which starts whatever app a scheme
// names, so fh passes on only the links its UI renders as links.
func TestFhRefusesToOpenOtherLinks(t *testing.T) {
	t.Parallel()
	o := &opener{}
	f := startWithOpener(t, o)
	c := f.authorisedClient()

	for _, link := range []string{
		"file:///etc/passwd",
		"vscode://some.extension/run",
		"javascript:alert(1)",
		"/Applications/Calculator.app",
		"https://",
		"",
	} {
		if status, _ := f.post(c, "/api/open-external", map[string]any{"url": link}); status != http.StatusBadRequest {
			t.Errorf("open %q: status %d, want 400", link, status)
		}
	}
	if got := o.opened(); len(got) != 0 {
		t.Errorf("opened %v, want nothing", got)
	}
}

func TestFhSaysWhenALinkCouldNotBeOpened(t *testing.T) {
	t.Parallel()
	f := startWithOpener(t, &opener{err: errors.New("no browser")})

	status, body := f.post(f.authorisedClient(), "/api/open-external", map[string]any{"url": "https://example.com"})

	if status != http.StatusInternalServerError || body["error"] == "" {
		t.Errorf("status %d, body %v; want 500 with the reason", status, body)
	}
}
