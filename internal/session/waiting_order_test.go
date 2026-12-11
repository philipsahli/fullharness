package session_test

import (
	"io"
	"log/slog"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/philipsahli/fullharness/internal/agent"
	"github.com/philipsahli/fullharness/internal/session"
)

// fh's notify event for a Session that starts Waiting must reach a tab before
// any later state of that Session: a test (#301) decides "no notification"
// by the later state, and a tab must not get a notification for a Session
// that has already moved on.
//
// The test drives session.Manager directly: it holds the EnteredWaiting hook
// open, and no HTTP or WebSocket route reaches that hook (#56).
//
// The hook looks at the Session (it is Idle again then) and gives the Idle
// state 200 ms to come. It can only come before the hook returns if fh lets
// a later state pass a notification still being decided. The 200 ms is not
// a wait for progress: a correct fh holds the Idle state until the hook
// returns, so no event can end it, and it passes every time. A broken fh
// fails when the look gets through within the 200 ms, which is most of the
// time.
func TestALaterStateWaitsForTheNotificationOfWaiting(t *testing.T) {
	var (
		mu     sync.Mutex
		events []string
		m      *session.Manager
	)
	record := func(e string) {
		mu.Lock()
		events = append(events, e)
		mu.Unlock()
	}
	var done sync.WaitGroup // the hook and the look at the Session
	done.Add(2)
	m = session.New(session.Config{
		LogDir: t.TempDir(),
		Broadcast: func(ev any) {
			if e, ok := ev.(map[string]any); ok && e["type"] == "session" {
				record(e["session"].(session.Summary).State)
			}
		},
		Log:          slog.New(slog.NewTextHandler(io.Discard, nil)),
		StartTimeout: 10 * time.Second,
		EnteredWaiting: func(sum session.Summary, _ string, _ bool) {
			viewed := make(chan struct{})
			// Its own goroutine: the hook must not call back into the
			// Session, and a correct fh blocks this look until it returns.
			go func() {
				_ = m.Viewing(sum.ID, "tab-1", true) // the Session exists; only the order of its states matters
				close(viewed)
				done.Done()
			}()
			select {
			case <-viewed:
			case <-time.After(200 * time.Millisecond):
			}
			record("notified")
			done.Done()
		},
	})
	t.Cleanup(m.StopAll)
	def := agent.Definition{ID: "fake", Name: "Fake", Command: []string{fakeAgentBin},
		Env: map[string]string{"FH_FAKE_SCRIPT": "{}"}}
	if _, err := m.Start(def, session.Launch{Project: t.TempDir(), Worktree: t.TempDir(), Branch: "main", Prompt: "hello"}); err != nil {
		t.Fatal(err)
	}
	finished := make(chan struct{})
	go func() { done.Wait(); close(finished) }()
	select {
	case <-finished:
	case <-time.After(10 * time.Second):
		t.Fatal("the Session never started Waiting, or looking at it never returned")
	}

	mu.Lock()
	defer mu.Unlock()
	// The Session is Idle before its first turn too; the Idle that counts is
	// the first one after Waiting.
	waiting, notified, idle := slices.Index(events, session.Waiting), slices.Index(events, "notified"), -1
	if waiting >= 0 {
		if i := slices.Index(events[waiting:], session.Idle); i >= 0 {
			idle = waiting + i
		}
	}
	if notified < 0 || idle < notified {
		t.Fatalf("events %v: want the Idle state after the notification of Waiting", events)
	}
}
