package session_test

import (
	"testing"
	"time"

	"github.com/philipsahli/fullharness/internal/session"
)

// waitBudget only guards against a hang. Each wait in this package's tests is for
// an event (a Broadcast, a turn end, a save) and goes on the moment it
// comes, so a passing test never waits the budget out, and a slow machine
// fails one only past 60 s (#258, #300). It is also the StartTimeout, so the
// product's own start deadline can't fail a slow start first. Same value as
// waitBudget in internal/app/fh_test.go and internal/server/requestlog_test.go.
// The one fixed time left is not a wait: the fake Agent's 2 s hold in the
// #239 test, which #602 covers.
const waitBudget = 60 * time.Second

// ready reports whether a Session in sum starts a turn on Prompt, instead of
// queuing the text: Idle, or Waiting only because a turn ended unseen.
func ready(sum session.Summary) bool {
	return sum.State == session.Idle || (sum.State == session.Waiting && sum.Waiting == session.WaitingTurn)
}

// readyBroadcast returns a Broadcast hook that passes each event to next
// (when not nil) and signals on the returned channel each time a Session's
// Summary shows it ready. The hook runs on the Session's goroutines, also
// after a test has stopped waiting, so it never blocks: it drops a signal
// while one is already pending. waitReady loses nothing by that, as it reads
// the state again after each signal.
func readyBroadcast(next func(any)) (hook func(any), signal <-chan struct{}) {
	ch := make(chan struct{}, 1)
	return func(ev any) {
		if next != nil {
			next(ev)
		}
		e, _ := ev.(map[string]any)
		if e["type"] != "session" {
			return
		}
		if sum, ok := e["session"].(session.Summary); ok && ready(sum) {
			select {
			case ch <- struct{}{}:
			default:
			}
		}
	}, ch
}

// waitReady waits until id is ready for a turn. It reads the state on each
// signal, since a signal can be left over from an earlier time it was ready.
// The state is set before its Summary is broadcast, so the signal for the
// change it waits for comes after it reads the old state.
func waitReady(t *testing.T, m *session.Manager, id string, signal <-chan struct{}) {
	t.Helper()
	for {
		d := detail(t, m, id)
		if ready(d.Summary) {
			return
		}
		select {
		case <-signal:
		case <-time.After(waitBudget):
			t.Fatalf("Session never became ready for a turn: %v", d.State)
		}
	}
}

// promptWhenReady sends text once id is ready, so it starts its own turn
// instead of joining the Queued message.
func promptWhenReady(t *testing.T, m *session.Manager, id, text string, signal <-chan struct{}) {
	t.Helper()
	waitReady(t, m, id, signal)
	if err := m.Prompt(id, text); err != nil {
		t.Fatalf("prompt %q: %v", text, err)
	}
}
