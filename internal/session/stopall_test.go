package session_test

import (
	"io"
	"log/slog"
	"sync"
	"testing"
	"time"

	"github.com/philipsahli/fullharness/internal/agent"
	"github.com/philipsahli/fullharness/internal/session"
)

// StopAll returns only once the Sessions are done saving: a save still
// running on a Session's goroutine used to land after fh had closed, while
// a test's TempDir cleanup was removing fh's folder (#68).
//
// This test drives session.Manager directly, not the API: it needs a save
// held open while StopAll runs, and only the Persist callback can hold one.
func TestStopAllReturnsAfterTheSessionsLastSave(t *testing.T) {
	// The fake save holds the save a Session makes when it gets ready (the
	// first with an ACP session ID) until StopAll has stopped the Agent,
	// which the Session's Exited Summary shows. StopAll must wait for it:
	// one that returns at once finds it still held. No clock: the order is
	// read under mu, which the save sets as it ends (#300).
	var mu sync.Mutex
	var holdOnce, releaseOnce sync.Once
	var saveEnded bool
	held := make(chan struct{})
	release := make(chan struct{})
	m := session.New(session.Config{
		LogDir: t.TempDir(),
		Broadcast: func(ev any) {
			e, _ := ev.(map[string]any)
			if sum, ok := e["session"].(session.Summary); ok && e["type"] == "session" && sum.State == session.Exited {
				releaseOnce.Do(func() { close(release) })
			}
		},
		Log:          slog.New(slog.NewTextHandler(io.Discard, nil)),
		StartTimeout: waitBudget,
		Persist: func(saved []session.Saved) {
			hold := false
			if len(saved) == 1 && saved[0].ACPID != "" {
				holdOnce.Do(func() { hold = true })
			}
			if !hold {
				return
			}
			close(held)
			select {
			case <-release:
			case <-time.After(waitBudget):
				// Only a hang guard: the test fails below on saveEnded
				// still false if StopAll returned before this.
			}
			mu.Lock()
			saveEnded = true
			mu.Unlock()
		},
	})
	// A failed wait below must still stop the Agent before TempDir cleanup;
	// once is enough, and the check needs the call it times.
	var stopOnce sync.Once
	stopAll := func() { stopOnce.Do(m.StopAll) }
	t.Cleanup(stopAll)
	def := agent.Definition{ID: "fake", Name: "Fake", Command: []string{fakeAgentBin}}
	if _, err := m.Start(def, session.Launch{Project: t.TempDir(), Worktree: t.TempDir(), Branch: "main"}); err != nil {
		t.Fatal(err)
	}
	select {
	case <-held:
	case <-time.After(waitBudget):
		t.Fatal("the Session never saved itself as ready")
	}

	stopAll()

	mu.Lock()
	defer mu.Unlock()
	if !saveEnded {
		t.Error("StopAll returned while the Session's save was still running")
	}
}
