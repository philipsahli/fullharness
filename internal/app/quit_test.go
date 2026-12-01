package app_test

import (
	"net/http"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/philipsahli/fullharness/internal/app"
)

// Quit fh in the macOS app (#386): the app asks fh before it quits, and fh
// tells the window to warn while something runs. These tests call
// Instance.RequestQuit, as the app's quit hook does: no HTTP route starts a
// quit, because only the app's own menu and Cmd+Q may.

// waitQuitWarning reads events from tab until fh asks for the Quit warning.
func waitQuitWarning(t *testing.T, tab *websocket.Conn) {
	t.Helper()
	deadline := time.Now().Add(waitBudget)
	for time.Now().Before(deadline) {
		ev := nextEvent(t, tab, time.Until(deadline))
		if ev == nil {
			break
		}
		if ev["type"] == "quit-warning" {
			return
		}
	}
	t.Fatal("fh never asked for the Quit warning")
}

func TestQuitWithAWorkingSessionWarnsInsteadOfQuitting(t *testing.T) {
	t.Parallel()
	gate, _ := turnGate(t) // never opened: the Session works until fh stops
	f := startFhWithAgent(t, script{"default": []any{map[string]any{"waitFile": gate}}})
	_, tab, id, _ := newSessionIn(t, f, "long")
	waitState(t, tab, id, "working")

	if f.inst.RequestQuit() {
		t.Fatal("fh may quit at once while a Session is Working")
	}
	waitQuitWarning(t, tab)
}

func TestQuitWithNothingRunningGoesAheadAtOnce(t *testing.T) {
	t.Parallel()
	f := startFhWithAgent(t, script{})
	newSessionIn(t, f, "") // Idle

	if !f.inst.RequestQuit() {
		t.Error("fh asks before quitting with only an Idle Session")
	}
}

// The app's window can show an fh that a terminal started. Quitting the app
// leaves that fh and its Sessions running, so there is nothing to warn of.
func TestQuitOfALaunchThatHandedOffNeverWarns(t *testing.T) {
	t.Parallel()
	gate, _ := turnGate(t)
	first := startFhWithAgent(t, script{"default": []any{map[string]any{"waitFile": gate}}})
	_, tab, id, _ := newSessionIn(t, first, "long")
	waitState(t, tab, id, "working")

	second := startFhWith(t, app.Options{Dir: first.opts.Dir, Port: new(int)})

	if !second.inst.RequestQuit() {
		t.Error("a launch that handed off asks before quitting; its quit stops no Session")
	}
}

func TestTheQuitWarningsQuitButtonQuitsFh(t *testing.T) {
	t.Parallel()
	quits := make(chan struct{}, 2)
	opts := appOptions(t.TempDir())
	opts.Quit = func() { quits <- struct{}{} }
	f := startFhWith(t, opts)

	status, body := f.post(f.authorisedClient(), "/api/quit", nil)

	if status != http.StatusNoContent {
		t.Fatalf("POST /api/quit: status %d (%v), want 204", status, body)
	}
	select {
	case <-quits:
	case <-time.After(waitBudget):
		t.Fatal("fh never quit")
	}
}

// fh started from a terminal has no Quit warning; Ctrl+C stops it.
func TestFhWithoutAWindowHasNoQuitCommand(t *testing.T) {
	t.Parallel()
	f := startFh(t, t.TempDir())

	req, err := http.NewRequest("POST", f.origin()+"/api/quit", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Origin", f.origin())
	resp, err := f.authorisedClient().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	readBody(t, resp)
	if resp.StatusCode < 400 {
		t.Errorf("POST /api/quit: status %d, want a refusal", resp.StatusCode)
	}
	// fh still serves.
	if resp := get(t, f.authorisedClient(), f.origin()+"/api/state"); resp.StatusCode != http.StatusOK {
		t.Errorf("GET /api/state after the refused quit: status %d, want 200", resp.StatusCode)
	}
}
