package watch

import (
	"context"
	"errors"
	"fmt"
	"io"
	"syscall"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/philipsahli/fullharness/internal/app"
)

// Options are what Run needs from cmd/fh.
type Options struct {
	// Find reads launch.json of the fh to watch.
	Find func() (app.Launch, bool)
	// Start starts that fh detached from the terminal and returns its PID.
	// Its channel gets the fh's exit. StartLog is where that fh's output
	// goes.
	Start    func() (pid int, exited <-chan error, err error)
	StartLog string
	// Open opens a URL in the browser: the o key opens the followed
	// Session.
	Open func(url string) error
	// In and Out are the terminal; Bell gets the bell character.
	In        io.Reader
	Out, Bell io.Writer
	// Context, when not nil, closes the window when it ends: Bubble Tea
	// reads on after its input ends, so a test can't close it otherwise.
	Context context.Context
}

// startTimeout is how long Run waits for an fh to answer: one it started,
// or a slow one that launch.json names and whose process runs.
const startTimeout = 30 * time.Second

// processRuns reports whether process pid runs. Signal 0 checks without
// sending; EPERM means it runs as another user.
func processRuns(pid int) bool {
	if pid <= 0 {
		return false
	}
	err := syscall.Kill(pid, 0)
	return err == nil || errors.Is(err, syscall.EPERM)
}

// Run opens the Watch window on the fh Find names, starting one with
// Start when none answers, and returns when the user closes the window.
// fh runs on after that.
func Run(opts Options) error {
	li, started, err := ensure(opts.Find, processRuns, opts.Start, opts.StartLog, startTimeout)
	if err != nil {
		return err
	}
	m := newModel(time.Now, func() {
		_, _ = io.WriteString(opts.Bell, "\a") // a terminal that is gone has no bell to ring
	})
	m.api = fhAPI{find: opts.Find}
	sub := newSubscription()
	m.subscribe, m.detail, m.open = sub.set, detailReader(opts.Find), opener(opts.Find, opts.Open)
	parent := opts.Context
	if parent == nil {
		parent = context.Background()
	}
	ctx, cancel := context.WithCancel(parent)
	p := tea.NewProgram(m, tea.WithAltScreen(), tea.WithInput(opts.In), tea.WithOutput(opts.Out), tea.WithContext(ctx))
	defer cancel()
	c := &client{find: opts.Find, retry: time.Second, sub: sub}
	go c.follow(ctx, p.Send)
	if _, err := p.Run(); err != nil {
		return err
	}
	if started {
		// An fh without its app window has no Quit in its UI (only the
		// macOS app registers that route), so name the signal that stops it.
		_, _ = fmt.Fprintf(opts.Out, "fh watch started fh (pid %d); it runs on without the window. To stop it: kill %d\n",
			li.PID, li.PID) // the window closed already; nowhere else to report a failed write
	}
	return nil
}
