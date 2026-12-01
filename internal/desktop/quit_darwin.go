//go:build darwin && app

package desktop

import (
	"os"
	"os/signal"
	"sync/atomic"
	"syscall"

	"github.com/philipsahli/fullharness/internal/app"
)

// quitter decides whether a quit of the app goes ahead (#386). Quit fh in
// the menu-bar menu, Cmd+Q and the Dock's Quit all reach should, through
// Wails' ShouldQuit. While Sessions or Autopilot turns run, should refuses
// and the window shows the Quit warning; its Quit button comes back through
// now.
type quitter struct {
	// confirmed: the user picked Quit in the Quit warning, or a signal came.
	// should then lets the next quit through.
	confirmed atomic.Bool
	// quit quits the app (Wails' Quit) and show brings the window to the
	// front. Run sets both once the app and the window exist; nothing can
	// ask for a quit before that.
	quit func()
	show func()
}

// should answers Wails' ShouldQuit. macOS calls it on the main thread, so it
// must not wait: show, which Wails runs on the main thread itself, goes to
// its own goroutine.
func (q *quitter) should(inst *app.Instance) bool {
	if q.confirmed.Load() || inst.RequestQuit() {
		return true
	}
	go q.show()
	return false
}

// now quits without asking. It returns at once: it runs inside the request
// of the Quit button, and the quit closes the server that answers it.
func (q *quitter) now() {
	q.confirmed.Store(true)
	go q.quit()
}

// onSignals quits without asking on Ctrl+C and SIGTERM, as fh in a terminal
// does: whoever sends a signal can't answer a dialog. A second signal ends
// the process at once, for a stop that hangs.
func (q *quitter) onSignals() {
	signals := make(chan os.Signal, 2)
	signal.Notify(signals, os.Interrupt, syscall.SIGTERM)
	go func() {
		<-signals
		q.now()
		<-signals
		os.Exit(1)
	}()
}
