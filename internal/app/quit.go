package app

import (
	"context"
	"log/slog"
	"net/http"

	"github.com/philipsahli/fullharness/internal/server"
)

// RequestQuit is what the macOS app asks when the user picks Quit fh or
// presses Cmd+Q (#386). It reports whether fh may quit at once. While
// Sessions or Autopilot turns run it reports false and sends the
// "quit-warning" event; the app's window then shows the Quit warning, and
// its Quit button comes back through POST /api/quit.
//
// A launch that handed off to an fh that already runs may always quit: its
// quit stops no Session.
//
// It reads only what fh holds in memory and waits for no tab, so the app can
// call it from the main thread.
func (i *Instance) RequestQuit() bool {
	if i.srv == nil {
		return true
	}
	running := i.running()
	if !running.Any() {
		return true
	}
	// fh.log then says why a quit did not happen, or that the user went on.
	i.log.Info("quit asked: showing the Quit warning", "sessions", len(running.Sessions), "autopilotTurns", len(running.Autopilot))
	// Every tab gets the event, but only fh's own window acts on it
	// (web/src/Quit.tsx): the server can't tell the window from a tab.
	// In the background: a tab that doesn't read holds Broadcast for up to a
	// second, and the app calls this on its main thread.
	i.goBackground(func(context.Context) { i.srv.Broadcast(map[string]any{"type": "quit-warning"}) })
	return false
}

// registerQuitRoute is the Quit warning's Quit button. quit must return
// without waiting for fh to stop: it runs inside a request, and stopping fh
// closes the server.
func registerQuitRoute(srv *server.Server, quit func(), log *slog.Logger) {
	srv.Handle("POST /api/quit", func(w http.ResponseWriter, r *http.Request) {
		log.Info("quit confirmed in the Quit warning")
		w.WriteHeader(http.StatusNoContent)
		// The answer has to be on the wire before the server closes, or the
		// window shows "fh is not reachable" for the moment it has left.
		_ = http.NewResponseController(w).Flush() // an answer that got lost changes nothing: fh quits
		quit()
	})
}
