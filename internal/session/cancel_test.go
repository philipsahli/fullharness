package session_test

import (
	"encoding/json"
	"io"
	"log/slog"
	"testing"
	"time"

	"github.com/philipsahli/fullharness/internal/agent"
	"github.com/philipsahli/fullharness/internal/session"
)

// These tests drive session.Manager directly, not the API: they act from a
// Broadcast hook, which runs synchronously inside prompt() after the turn is
// Working and before session/prompt is written. Over HTTP and WebSocket that
// moment can't be hit on purpose, only by chance (#56).

// waitBudget only guards against a hang. A wait in this file is for an event
// (a Broadcast, a turn end) and goes on the moment it comes, so a passing
// test never waits the budget out, and a slow machine fails one only past
// 60 s (#258). It is also the StartTimeout, so the product's own start
// deadline can't fail a slow start first. Same value as waitBudget in
// internal/app/fh_test.go and internal/server/requestlog_test.go. Two timings
// are left: the fixed sleep in the overtaking test (#533) and the 2 s hold in
// the #239 test (#602).
const waitBudget = 60 * time.Second

// startHooked starts a Session of the fake Agent running script and waits
// until it is Idle. It calls onItem from the Broadcast hook for each item
// the Session emits. It returns the Manager, the Session ID, and the channel
// of turn ends.
func startHooked(t *testing.T, script map[string]any, onItem func(m *session.Manager, id string, it session.Item)) (*session.Manager, string, chan session.TurnEnd) {
	t.Helper()
	js, err := json.Marshal(script)
	if err != nil {
		t.Fatal(err)
	}
	var m *session.Manager
	ends := make(chan session.TurnEnd, 4)
	// The hook runs on the Session's goroutines, also after the wait below
	// is over: it must never block, so it drops an Idle nobody waits for.
	idle := make(chan struct{}, 1)
	m = session.New(session.Config{
		LogDir: t.TempDir(),
		Broadcast: func(ev any) {
			e, _ := ev.(map[string]any)
			switch e["type"] {
			case "session":
				if sum, ok := e["session"].(session.Summary); ok && sum.State == session.Idle {
					select {
					case idle <- struct{}{}:
					default:
					}
				}
			case "item":
				// The ID comes from the event: Start hasn't returned it yet
				// when the start-up items are emitted.
				if it, ok := e["item"].(session.Item); ok {
					id, _ := e["session"].(string)
					onItem(m, id, it)
				}
			}
		},
		Log:          slog.New(slog.NewTextHandler(io.Discard, nil)),
		StartTimeout: waitBudget,
		TurnEnded:    func(e session.TurnEnd) { ends <- e },
	})
	t.Cleanup(m.StopAll)
	def := agent.Definition{ID: "fake", Name: "Fake", Command: []string{fakeAgentBin},
		Env: map[string]string{"FH_FAKE_SCRIPT": string(js)}}
	sum, err := m.Start(def, session.Launch{Project: t.TempDir(), Worktree: t.TempDir(), Branch: "main"})
	if err != nil {
		t.Fatal(err)
	}
	// Prompt queues while Starting; wait for Idle so "go" starts a turn.
	select {
	case <-idle:
	case <-time.After(waitBudget):
		t.Fatalf("Session never became Idle: %v", detail(t, m, sum.ID).State)
	}
	return m, sum.ID, ends
}

// onUserGo returns an onItem hook that calls f when the user item "go" is
// emitted: prompt() does that after the turn is Working and before it
// writes session/prompt.
func onUserGo(f func(m *session.Manager, id string)) func(*session.Manager, string, session.Item) {
	return func(m *session.Manager, id string, it session.Item) {
		if it.Type == "user" && it.Text == "go" {
			f(m, id)
		}
	}
}

func detail(t *testing.T, m *session.Manager, id string) session.Detail {
	t.Helper()
	d, err := m.Get(id)
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func nextEnd(t *testing.T, ends chan session.TurnEnd, what string) session.TurnEnd {
	t.Helper()
	select {
	case e := <-ends:
		return e
	case <-time.After(waitBudget):
		t.Fatalf("%s never ended: the cancel was lost", what)
		return session.TurnEnd{}
	}
}

// A cancel that comes after the Session shows Working but before fh has
// sent session/prompt must still end the turn (#56). The SDK applies a
// cancel only to prompts that arrived before it, so fh mustn't send that
// prompt at all.
func TestACancelBeforeThePromptIsSentEndsTheTurn(t *testing.T) {
	// The Agent ends a turn only when cancelled: a cancel it never applies
	// leaves the turn running.
	cancelled := make(chan error, 1)
	m, id, ends := startHooked(t, map[string]any{"default": []any{map[string]any{"waitCancel": true}}},
		onUserGo(func(m *session.Manager, id string) { cancelled <- m.Cancel(id) }))
	if err := m.Prompt(id, "go"); err != nil {
		t.Fatal(err)
	}

	select {
	case err := <-cancelled:
		if err != nil {
			t.Fatalf("cancel: %v", err)
		}
	case <-time.After(waitBudget):
		t.Fatal("the user's message was never emitted")
	}
	if e := nextEnd(t, ends, "the turn"); e.StopReason != "cancelled" || e.Err != nil {
		t.Errorf("turn end = %+v, want cancelled", e)
	}
	if st := detail(t, m, id).State; st != session.Idle {
		t.Errorf("state = %v, want Idle", st)
	}
}

// Send now pressed before the prompt goes out ends that turn unsent and
// sends the Queued message as the next turn (#56).
func TestSendNowBeforeThePromptIsSentSendsTheQueuedMessage(t *testing.T) {
	// "go" ends only when cancelled, so if it were sent the cancel would be
	// lost and no turn would end; "next" answers and ends normally.
	sent := make(chan error, 1)
	m, id, ends := startHooked(t, map[string]any{"prompts": map[string]any{
		"go":   []any{map[string]any{"waitCancel": true}},
		"next": []any{map[string]any{"say": "got next"}},
	}}, onUserGo(func(m *session.Manager, id string) {
		if err := m.Prompt(id, "next"); err != nil {
			sent <- err
			return
		}
		_, err := m.Queued(id, session.QueuedSendNow)
		sent <- err
	}))
	if err := m.Prompt(id, "go"); err != nil {
		t.Fatal(err)
	}

	select {
	case err := <-sent:
		if err != nil {
			t.Fatalf("queue and send now: %v", err)
		}
	case <-time.After(waitBudget):
		t.Fatal("the user's message was never emitted")
	}
	if e := nextEnd(t, ends, "the first turn"); e.StopReason != "cancelled" || e.Err != nil {
		t.Errorf("first turn end = %+v, want cancelled", e)
	}
	if e := nextEnd(t, ends, "the Queued message's turn"); e.StopReason != "end_turn" || e.Err != nil {
		t.Errorf("second turn end = %+v, want end_turn", e)
	}
	d := detail(t, m, id)
	if d.Queued != "" || d.Unsent != "" {
		t.Errorf("queued = %q, unsent = %q; want both empty", d.Queued, d.Unsent)
	}
	// Start-up notices come before "go"; compare from "go" on.
	var got []string
	for _, it := range d.Transcript {
		if line := it.Type + ": " + it.Text; len(got) > 0 || line == "user: go" {
			got = append(got, line)
		}
	}
	want := []string{"user: go", "notice: Turn cancelled.", "user: next", "agent: got next"}
	if len(got) != len(want) {
		t.Fatalf("transcript = %q, want %q", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("transcript = %q, want %q", got, want)
		}
	}
}

// A cancel written to the Agent just before session/prompt reaches it
// first, and the SDK drops a cancel that arrives before its prompt. fh
// must resend it so the turn still ends (#56, #155).
func TestACancelThatOvertakesThePromptStillEndsTheTurn(t *testing.T) {
	cancelled := make(chan error, 1)
	m, id, ends := startHooked(t, map[string]any{"default": []any{map[string]any{"waitCancel": true}}},
		func(*session.Manager, string, session.Item) {})
	session.SetBeforePromptWrite(t, func(string) {
		cancelled <- m.Cancel(id)
		// Give the cancel time to reach the Agent before the prompt does.
		time.Sleep(50 * time.Millisecond) //nolint:forbidigo // #533
	})
	if err := m.Prompt(id, "go"); err != nil {
		t.Fatal(err)
	}

	select {
	case err := <-cancelled:
		if err != nil {
			t.Fatalf("cancel: %v", err)
		}
	case <-time.After(waitBudget):
		t.Fatal("the prompt was never written")
	}
	if e := nextEnd(t, ends, "the turn"); e.StopReason != "cancelled" || e.Err != nil {
		t.Errorf("turn end = %+v, want cancelled", e)
	}
	if st := detail(t, m, id).State; st != session.Idle {
		t.Errorf("state = %v, want Idle", st)
	}
}

// A cancel that reaches the Agent while it is busy with something it can't
// interrupt (a model call, here a hold) must still end the turn as
// "cancelled". The fake Agent's next message then fails on the cancelled
// context; it used to answer the prompt with that RPC error, "context
// canceled", which fh shows as a failed turn (#239).
func TestACancelDuringAStepTheAgentCantInterruptEndsTheTurnCancelled(t *testing.T) {
	// Cancel once the Agent is in the hold: "started" comes just before it.
	started := make(chan struct{}, 1)
	m, id, ends := startHooked(t, map[string]any{"default": []any{
		map[string]any{"say": "started"},
		map[string]any{"holdMs": 2000},
		map[string]any{"say": "late"},
	}}, func(_ *session.Manager, _ string, it session.Item) {
		if it.Type == "agent" && it.Text == "started" {
			select {
			case started <- struct{}{}:
			default:
			}
		}
	})
	if err := m.Prompt(id, "go"); err != nil {
		t.Fatal(err)
	}
	select {
	case <-started:
	case <-time.After(waitBudget):
		t.Fatal("the Agent never said started")
	}
	if err := m.Cancel(id); err != nil {
		t.Fatalf("cancel: %v", err)
	}

	if e := nextEnd(t, ends, "the turn"); e.StopReason != "cancelled" || e.Err != nil {
		t.Errorf("turn end = %+v, want cancelled with no error", e)
	}
}
