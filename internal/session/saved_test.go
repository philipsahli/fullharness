package session_test

import (
	"io"
	"log/slog"
	"reflect"
	"testing"
	"time"

	"github.com/philipsahli/fullharness/internal/agent"
	"github.com/philipsahli/fullharness/internal/session"
	"github.com/philipsahli/fullharness/internal/tracker"
)

// This test drives session.Manager directly, not the API: the ACP session
// ID, session/load support and the saved settings are in state.json but in
// no HTTP or WebSocket answer, so only the Persist callback shows them.
func TestASavedSessionSurvivesASaveAndRestore(t *testing.T) {
	kept := session.Saved{
		ID: "s-kept", ACPID: "acp-1", Agent: "fake", Project: "/repo", Worktree: "/repo.worktrees/feature",
		Title: "Add login", AutoApprove: true, Autopilot: true, CanLoad: true,
		Purpose: "Let users log in", PurposeSource: session.PurposeUser, PurposeAddition: "Fix the billing page",
		Link:     &tracker.Link{Feature: "#7", Ticket: "#8", AllTickets: true, Attached: true},
		Idea:     session.Idea{Name: "Login", KnownSpecs: []string{"#3"}, SpecsRead: true},
		Settings: session.Settings{Mode: "plan", Options: []session.OptionValue{{ID: "model", Value: "opus"}}},
	}
	// A field added to Saved without a value here fails, so the round trip
	// below covers it too.
	if zero := zeroFields(reflect.ValueOf(kept), "Saved"); len(zero) > 0 {
		t.Fatalf("give these fields a value in the test: %v", zero)
	}

	saves := make(chan []session.Saved, 4)
	m := session.New(session.Config{
		LogDir:       t.TempDir(),
		Broadcast:    func(any) {},
		Log:          slog.New(slog.NewTextHandler(io.Discard, nil)),
		StartTimeout: waitBudget,
		Persist:      func(s []session.Saved) { saves <- s },
	})
	m.Restore([]session.Saved{kept, {ID: "s-closed", Agent: "fake", Worktree: "/other"}}, func(id string) (agent.Definition, bool) {
		return agent.Definition{ID: id, Name: "Fake"}, true
	})
	// Closing the other Session saves the rest, kept among them.
	if err := m.Close("s-closed", false); err != nil {
		t.Fatal(err)
	}

	var got []session.Saved
	select {
	case got = <-saves:
	case <-time.After(waitBudget):
		t.Fatal("closing a Session saved nothing")
	}
	if len(got) != 1 || !reflect.DeepEqual(got[0], kept) {
		t.Errorf("saved after Restore:\n%+v\nwant:\n%+v", got, []session.Saved{kept})
	}
}

// zeroFields lists the fields of v, a struct, that hold their zero value,
// looking inside embedded structs, struct fields and pointers to structs.
func zeroFields(v reflect.Value, path string) []string {
	var out []string
	for i := range v.NumField() {
		f, name := v.Field(i), path+"."+v.Type().Field(i).Name
		if f.Kind() == reflect.Pointer && !f.IsNil() {
			f = f.Elem()
		}
		switch {
		case f.IsZero():
			out = append(out, name)
		case f.Kind() == reflect.Struct:
			out = append(out, zeroFields(f, name)...)
		}
	}
	return out
}
