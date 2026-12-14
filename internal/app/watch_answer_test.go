package app_test

import (
	"bytes"
	"context"
	"errors"
	"io"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/philipsahli/fullharness/internal/app"
	"github.com/philipsahli/fullharness/internal/watch"
)

// windowOutput is the Watch window's terminal, written by the window and
// read by the test.
type windowOutput struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (o *windowOutput) Write(p []byte) (int, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.b.Write(p)
}

func (o *windowOutput) String() string {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.b.String()
}

// fh watch answers a permission request (#708): the Watch window, attached
// to this fh over its API with the launch token, sends allow on a, and the
// fake Agent's turn goes on with the option it got.
func TestWatchWindowAnswersAPermissionRequest(t *testing.T) {
	t.Parallel()
	f := startFhWithAgent(t, askScript(nil))
	c, tab, id, req := askAndWait(t, f)
	li, ok := app.ReadLaunch(f.opts.Dir)
	if !ok {
		t.Fatal("no launch.json")
	}

	keys, typed := io.Pipe()
	var out windowOutput
	closed := make(chan error, 1)
	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		closed <- watch.Run(watch.Options{
			Find:    func() (app.Launch, bool) { return li, true },
			Start:   func() (int, <-chan error, error) { return 0, nil, errors.New("fh runs already") },
			In:      keys,
			Out:     &out,
			Bell:    io.Discard,
			Context: ctx,
		})
	}()
	// A test that failed before q closes the window here: Bubble Tea
	// ignores the end of its input, so only the context stops it.
	t.Cleanup(func() {
		cancel()
		_ = typed.Close() // the reader is gone with the window
		// Waits for the window to close. After q the test put nil back;
		// after a cancel the window ends with Bubble Tea's kill error.
		if err := <-closed; err != nil {
			t.Logf("fh watch, stopped by the cleanup: %v", err)
		}
	})

	deadline := time.Now().Add(waitBudget)
	for !strings.Contains(out.String(), req["title"].(string)) {
		if time.Now().After(deadline) {
			t.Fatalf("the window never listed the request:\n%s", out.String())
		}
		// A poll inside a deadline loop: the window's terminal is the only
		// thing that says it has fh's state.
		time.Sleep(20 * time.Millisecond) //nolint:forbidigo // poll in a deadline loop
	}
	if _, err := typed.Write([]byte("a")); err != nil {
		t.Fatal(err)
	}
	waitClearedAndEnded(t, tab, id)
	if got := lastAgentText(t, f, c, id); got != "permission=allow-once" {
		t.Errorf("agent saw %q, want permission=allow-once", got)
	}

	if _, err := typed.Write([]byte("q")); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-closed:
		closed <- nil // for the cleanup, which waits on it
		if err != nil {
			t.Fatalf("fh watch: %v", err)
		}
	case <-time.After(waitBudget):
		t.Fatal("q didn't close the window")
	}
}
