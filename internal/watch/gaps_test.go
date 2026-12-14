package watch

import (
	"slices"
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

// waitLine is the first line of the item whose title, its second line,
// holds title, and the index of that item among the items shown.
func waitLine(t *testing.T, view, title string) (head string, index int) {
	t.Helper()
	lines := strings.Split(view, "\n")
	index = -1
	for i, l := range lines {
		// An item's first line is its bar, then its kind in capitals.
		rest := strings.TrimPrefix(strings.TrimPrefix(l, "┃ "), "▌ ")
		if rest == l || !slices.ContainsFunc([]string{waitPermission, waitStop, waitMerge}, func(k string) bool {
			return strings.HasPrefix(rest, strings.ToUpper(k))
		}) {
			continue
		}
		index++
		if i+1 < len(lines) && strings.Contains(lines[i+1], title) {
			return l, index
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

// fhWith is a snapshot of one Project with Autopilot on, then msgs.
func fhWith(msgs ...string) []tea.Msg {
	out := []tea.Msg{connected(), eventMsg(`{"type":"snapshot","launch":"launch-1","projects":[{"path":"/repos/fullharness","name":"fullharness","autopilot":true}],"inbox":[],"autopilot":[],"prItems":[]}`)}
	for _, m := range msgs {
		out = append(out, eventMsg(m))
	}
	return out
}

// A Merge Stop point with no Ticket is one wait with the Merge PR #N item
// of its Feature, and two such Stop points in two Features are two waits,
// not one key ("pr 0") for both.
func TestMergeStopPointWithoutATicket(t *testing.T) {
	stop := func(features ...string) string {
		var sts []string
		for _, f := range features {
			sts = append(sts, `{"project":"/repos/fullharness","feature":"`+f+`","kind":"waiting","reason":"merge","skill":"code-review","waitingSince":"2026-12-11T11:50:00Z"}`)
		}
		return `{"type":"autopilot","statuses":[` + strings.Join(sts, ",") + `]}`
	}
	item := `{"type":"prItems","items":[{"kind":"merge","project":"/repos/fullharness","feature":"382","featureTitle":"Login page","ticket":"394","ticketTitle":"Add the login form","pr":{"number":698},"waitingSince":"2026-12-11T11:50:00Z"}]}`

	m := runWindow(t, nil, fhWith(stop("382", "470"))...)
	ws := m.st.waits()
	if len(ws) != 2 || ws[0].key == ws[1].key {
		t.Errorf("two Features at Merge without a Ticket: %+v, want two waits with their own keys", ws)
	}
	m = runWindow(t, nil, fhWith(stop("382"), item)...)
	if ws := m.st.waits(); len(ws) != 1 || ws[0].title != "PR #698 Add the login form" {
		t.Errorf("a Merge Stop point without a Ticket and its PR item: %+v, want the one merge wait of PR #698", ws)
	}
}

// A PR item with no Ticket and no waitingSince doesn't take its start from
// a merge status of no Ticket: that status names another PR.
func TestMergeItemWithoutATicketTakesNoStartFromAnotherStatus(t *testing.T) {
	status := `{"type":"autopilot","statuses":[{"project":"/repos/fullharness","feature":"470","kind":"idle","reason":"merge-waits","why":{"reason":"merge-waits"},"since":"2026-12-11T09:00:00Z","waitingSince":"2026-12-11T09:00:00Z"}]}`
	item := `{"type":"prItems","items":[{"kind":"merge","project":"/repos/fullharness","feature":"382","featureTitle":"Login page","pr":{"number":700,"head":"0a1b2c3d4e5f60718293a4b5c6d7e8f901234567"}}]}`
	m := runWindow(t, nil, fhWith(status, item)...)
	if ws := m.st.waits(); len(ws) != 1 || !ws[0].since.IsZero() {
		t.Errorf("waits %+v, want PR #700 with an unknown start", ws)
	}
}

// Only an Inbox item of type permission is a permission wait with the
// allow keys. An item of another type that fh may add later, with the
// same request fields, is not: a key would send it an answer it can't
// take.
func TestOnlyAPermissionItemGetsAllowKeys(t *testing.T) {
	inbox := `{"type":"inbox","inbox":[{"type":"question","id":"q1","session":"s1","sessionTitle":"Implement #690","project":"/repos/fullharness","title":"Which colour?","status":"pending","createdAt":"2026-12-11T11:58:00Z"}]}`
	m := runWindow(t, nil, fhWith(inbox)...)
	if ws := m.st.waits(); len(ws) != 0 {
		t.Errorf("waits %+v, want none for an Inbox item that is no permission request", ws)
	}
}

// A terminal too short for the window shows its top: the header first,
// then the summary and the key line, and cuts the waits and the feed.
// Bubble Tea drops the lines over the terminal's height from the top.
func TestShortTerminalKeepsTheHeader(t *testing.T) {
	for h := 1; h <= 8; h++ {
		m := closeWindow(t, openAnswers(t, newFakeAPI(t), h))
		lines := strings.Split(stripped(m), "\n")
		if len(lines) > h || !strings.HasPrefix(lines[0], "fh watch · connected") {
			t.Errorf("%d lines high, the window is %d lines:\n%s", h, len(lines), strings.Join(lines, "\n"))
			continue
		}
		if h >= 3 && !strings.HasPrefix(lines[1], "Now ") || h >= 3 && !strings.HasPrefix(lines[len(lines)-1], "↑↓ select") {
			t.Errorf("%d lines high: want the summary second and the key line last:\n%s", h, strings.Join(lines, "\n"))
		}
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
