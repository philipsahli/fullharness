package app_test

import (
	"errors"
	"net/http"
	"path/filepath"
	"sync"
	"testing"

	"github.com/philipsahli/fullharness/internal/app"
)

// opener stands in for the app's way to open a link outside its window.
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

// startApp starts fh the way the macOS app does: with a way to open links
// outside its window.
func startApp(t *testing.T, o *opener) *fh {
	t.Helper()
	opts := appOptions(t.TempDir())
	opts.OpenExternal = o.open
	return startFhWith(t, opts)
}

func TestTheAppOpensWebAndVSCodeFileLinksOutsideItsWindow(t *testing.T) {
	t.Parallel()
	o := &opener{}
	f := startApp(t, o)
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
func TestTheAppRefusesOtherLinks(t *testing.T) {
	t.Parallel()
	o := &opener{}
	f := startApp(t, o)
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

func TestTheAppSaysWhenALinkCouldNotBeOpened(t *testing.T) {
	t.Parallel()
	f := startApp(t, &opener{err: errors.New("no browser")})

	status, body := f.post(f.authorisedClient(), "/api/open-external", map[string]any{"url": "https://example.com"})

	if status != http.StatusInternalServerError || body["error"] == "" {
		t.Errorf("status %d, body %v; want 500 with the reason", status, body)
	}
}

func TestTheSnapshotSaysWhetherFhRunsAsTheApp(t *testing.T) {
	t.Parallel()
	inApp := startApp(t, &opener{})
	if got := inApp.state(inApp.authorisedClient())["app"]; got != true {
		t.Errorf("app = %v in the app, want true", got)
	}

	inTab := startFhWith(t, appOptions(t.TempDir()))
	if got := inTab.state(inTab.authorisedClient())["app"]; got != false {
		t.Errorf("app = %v in a browser tab, want false", got)
	}
}

func TestTheDefaultFolderIsUnderTheHomeFolder(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)

	got, err := app.DefaultDir()
	if err != nil {
		t.Fatal(err)
	}
	if want := filepath.Join(home, ".config", "fullharness"); got != want {
		t.Errorf("DefaultDir() = %q, want %q", got, want)
	}
}
