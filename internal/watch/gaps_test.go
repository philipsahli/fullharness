package watch

import (
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
	"github.com/charmbracelet/x/exp/teatest"
)

// Gaps the reviews of #707–#709 left open (#721). The edge cases here are
// ones a real fh doesn't send today (an fh before #710, a merge wait with
// no Ticket, an Inbox item of another type), so their messages are written
// by hand, each in the order fh sends its events: "autopilot" before
// "prItems".

// waitLine is the first line of the item whose title holds title, and
// the index of that item among the waits.
func waitLine(t *testing.T, view, title string) (head string, index int) {
	t.Helper()
	lines := strings.Split(view, "\n")
	index = -1
	for i, l := range lines {
		if strings.Contains(l, " · waited") || strings.Contains(l, "MERGE") || strings.Contains(l, "STOP POINT") || strings.Contains(l, "PERMISSION") {
			if strings.HasPrefix(l, "┃ ") || strings.HasPrefix(l, "▌ ") {
				index++
				if i+1 < len(lines) && strings.Contains(lines[i+1], title) {
					return l, index
				}
			}
		}
	}
	t.Fatalf("no wait %q in:\n%s", title, view)
	return "", -1
}

// A merge item from an fh before #710 has no waitingSince, and no
// Autopilot status names its Ticket: its start is unknown. It says no
// waited time (not "waited 106751d23h") and sorts after the waits whose
// start is known.
func TestWaitWithNoStartShowsNoDuration(t *testing.T) {
	snap := edited(t, func(s map[string]any) {
		it := object(list(s, "prItems")[0])
		delete(it, "waitingSince")
	})
	m := closeWindow(t, openAnswersWith(t, newFakeAPI(t), 44, snap))
	view := stripped(m)
	head, i := waitLine(t, view, "PR #698")
	if strings.Contains(head, "waited") {
		t.Errorf("a wait of unknown start says %q", head)
	}
	if n := len(m.st.waits()); i != n-1 {
		t.Errorf("the wait of unknown start is wait %d of %d, want the last:\n%s", i, n, view)
	}
}

// openAnswersWith is openAnswers on snapshot snap instead of answers.json.
func openAnswersWith(t *testing.T, api *fakeAPI, h int, snap tea.Msg) *teatest.TestModel {
	t.Helper()
	m := newModel(func() time.Time { return now }, nil)
	m.api = fhAPI{find: api.find}
	tm := teatest.NewTestModel(t, m, teatest.WithInitialTermSize(80, h))
	tm.Send(connected())
	tm.Send(snap)
	return tm
}

// stripped is the window's last frame without colours.
func stripped(m *model) string { return ansi.Strip(m.View()) }
