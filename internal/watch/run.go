package watch

import (
	"context"
	"fmt"
	"io"
	"time"

	tea "github.com/charmbracelet/bubbletea"
)

// Options are what Run needs from cmd/fh.
type Options struct {
	// Find reads launch.json of the fh to watch.
	Find func() (Endpoint, bool)
	// Start starts that fh detached from the terminal. Its channel gets
	// the fh's exit.
	Start func() (<-chan error, error)
	// In and Out are the terminal; Bell gets the bell character.
	In        io.Reader
	Out, Bell io.Writer
}

// startTimeout is how long Run waits for an fh it started to answer.
const startTimeout = 30 * time.Second

// Run opens the Watch window on the fh Find names, starting one with
// Start when none answers, and returns when the user closes the window.
// fh runs on after that.
func Run(opts Options) error {
	ep, started, err := ensure(opts.Find, opts.Start, startTimeout)
	if err != nil {
		return err
	}
	m := newModel(time.Now, func() { _, _ = io.WriteString(opts.Bell, "\a") })
	p := tea.NewProgram(m, tea.WithAltScreen(), tea.WithInput(opts.In), tea.WithOutput(opts.Out))
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	c := &client{find: opts.Find, retry: time.Second}
	go c.follow(ctx, p.Send)
	if _, err := p.Run(); err != nil {
		return err
	}
	if started {
		_, _ = fmt.Fprintf(opts.Out, "fh watch started fh on port %d; it runs on without the window. Quit it from the app or the browser.\n", ep.Port)
	}
	return nil
}
