package watch

import (
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
	"github.com/charmbracelet/x/exp/teatest"
)

// Roadmap candidates (#702) is the Project's own Stop point, with no
// Feature: the window lists it as a wait of the Project, answered in the
// app, and doesn't count it as a Now Feature. testdata/candidates.jsonl is
// recorded from a real fh by TestRecordWatchCandidates in internal/app.
func TestWindowRoadmapCandidates(t *testing.T) {
	at, msgs := recording(t, "candidates.jsonl")
	m := newModel(func() time.Time { return at.Add(3 * time.Minute) }, nil)
	tm := teatest.NewTestModel(t, m, teatest.WithInitialTermSize(80, 24))
	tm.Send(connected())
	for _, msg := range msgs {
		tm.Send(tea.Msg(msg))
	}
	tm.Type("q")
	final := tm.FinalModel(t, teatest.WithFinalTimeout(10*time.Second)).(*model)

	view := ansi.Strip(final.View())
	for _, want := range []string{"Roadmap candidates · shop", "#search, #billing", "answer in the app"} {
		if !strings.Contains(view, want) {
			t.Errorf("the window\n%s\nwants %q", view, want)
		}
	}
	if strings.Contains(view, "shop #") {
		t.Errorf("the window\n%s\nnames a Feature \"\" (shop #)", view)
	}
	requireGolden(t, final)
}
