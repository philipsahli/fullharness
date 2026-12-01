package app_test

import (
	"net/http"
	"sync/atomic"
	"testing"

	"github.com/philipsahli/fullharness/internal/app"
)

// startWithWindow starts fh the way the macOS app does: with a way to bring
// its own window to the front. shown counts the calls.
func startWithWindow(t *testing.T, dir string) (f *fh, shown *atomic.Int32) {
	t.Helper()
	shown = &atomic.Int32{}
	opts := appOptions(dir)
	opts.ShowWindow = func() { shown.Add(1) }
	return startFhWith(t, opts), shown
}

func TestFhCommandShowsTheWindowOfTheRunningApp(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	_, shown := startWithWindow(t, dir)

	if !app.ShowRunningWindow(dir) {
		t.Fatal("ShowRunningWindow = false, want true: the running fh has a window")
	}
	if got := shown.Load(); got != 1 {
		t.Errorf("the running fh showed its window %d times, want 1", got)
	}
}

// An fh started from a terminal has no window; the caller then opens its own.
func TestFhCommandFindsNoWindowOnAnFhWithoutOne(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	startFh(t, dir)

	if app.ShowRunningWindow(dir) {
		t.Error("ShowRunningWindow = true, want false: the running fh has no window")
	}
}

func TestFhCommandFindsNoWindowWhenNothingRuns(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()

	if app.ShowRunningWindow(dir) {
		t.Error("ShowRunningWindow = true in an empty folder, want false")
	}

	f, shown := startWithWindow(t, dir)
	f.stop()
	if app.ShowRunningWindow(dir) {
		t.Error("ShowRunningWindow = true after fh stopped, want false")
	}
	if got := shown.Load(); got != 0 {
		t.Errorf("a stopped fh showed its window %d times, want 0", got)
	}
}

// Showing the window is a command: like every other, it needs the token and
// fh's own Origin, so no web page can pull the window to the front.
func TestShowWindowNeedsTheTokenAndFhsOrigin(t *testing.T) {
	t.Parallel()
	f, shown := startWithWindow(t, t.TempDir())

	req, err := http.NewRequest("POST", f.origin()+"/api/show-window", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Origin", f.origin())
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	readBody(t, resp)
	if resp.StatusCode != http.StatusUnauthorized {
		t.Errorf("without the token: status %d, want 401", resp.StatusCode)
	}

	req, err = http.NewRequest("POST", f.origin()+"/api/show-window", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Origin", "https://example.com")
	resp, err = f.authorisedClient().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	readBody(t, resp)
	if resp.StatusCode != http.StatusForbidden {
		t.Errorf("from another origin: status %d, want 403", resp.StatusCode)
	}

	if got := shown.Load(); got != 0 {
		t.Errorf("fh showed its window %d times, want 0", got)
	}
}
