package session_test

import (
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/philipsahli/fullharness/internal/agent"
	"github.com/philipsahli/fullharness/internal/session"
)

// This test drives session.Manager directly, not the API: the window it
// checks lies between the remove route's last look at the Sessions and
// their close, which no HTTP request can hold open. Remove Worktree
// reserves the Worktree, fetches for up to a minute, and only then closes
// the Sessions the user confirmed; a prompt in that time turns an Idle
// Session Working, and fh never closes a Working Session (#566).
func TestASessionThatWentWorkingSinceTheReservationIsNotClosedForTheRemoval(t *testing.T) {
	gate := filepath.Join(t.TempDir(), "gate")
	script, err := json.Marshal(map[string]any{"default": []any{map[string]any{"waitFile": gate}}})
	if err != nil {
		t.Fatal(err)
	}
	m := session.New(session.Config{
		LogDir:       t.TempDir(),
		Broadcast:    func(any) {},
		Log:          slog.New(slog.NewTextHandler(io.Discard, nil)),
		StartTimeout: 10 * time.Second,
	})
	t.Cleanup(m.StopAll)
	t.Cleanup(func() { _ = os.WriteFile(gate, nil, 0o600) }) // lets the held turn end; a failed write only slows StopAll
	def := agent.Definition{ID: "fake", Name: "Fake", Command: []string{fakeAgentBin},
		Env: map[string]string{"FH_FAKE_SCRIPT": string(script)}}
	wt := t.TempDir()
	sum, err := m.Start(def, session.Launch{Project: t.TempDir(), Worktree: wt, Branch: "done"})
	if err != nil {
		t.Fatal(err)
	}
	waitFor := func(state string) {
		t.Helper()
		for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(10 * time.Millisecond) { //nolint:forbidigo // polls inside a deadline loop
			if d, err := m.Get(sum.ID); err == nil && d.State == state {
				return
			}
			if time.Now().After(deadline) {
				t.Fatalf("the Session never became %s", state)
			}
		}
	}
	waitFor(session.Idle)
	release, err := m.ReserveRemoval(wt, []string{sum.ID})
	if err != nil {
		t.Fatalf("reserve: %v", err)
	}
	defer release()
	// The user writes to the Session while the removal fetches.
	if err := m.Prompt(sum.ID, "work"); err != nil {
		t.Fatal(err)
	}
	waitFor(session.Working)

	err = m.CloseForRemoval(wt, []string{sum.ID})

	var busy session.BusyError
	if !errors.As(err, &busy) || busy.State != session.Working {
		t.Errorf("close for removal: %v, want BusyError working", err)
	}
	if !slices.ContainsFunc(m.List(), func(s session.Summary) bool { return s.ID == sum.ID }) {
		t.Error("the Working Session was closed")
	}
}
