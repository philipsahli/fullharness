package watch

import (
	"encoding/json"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/exp/teatest"
)

// Fixes from the review of #717: a wait that goes while the user answers
// it, the merge head the user saw, and what the item says after an answer.

// edited is answers.json after edit, as a new snapshot from fh.
func edited(t *testing.T, edit func(s map[string]any)) eventMsg {
	t.Helper()
	var s map[string]any
	if err := json.Unmarshal(recorded(t, "answers.json"), &s); err != nil {
		t.Fatal(err)
	}
	edit(s)
	b, err := json.Marshal(s)
	if err != nil {
		t.Fatal(err)
	}
	return eventMsg(b)
}

// list is s[name] as a list of objects.
func list(s map[string]any, name string) []any { return s[name].([]any) }

func object(v any) map[string]any { return v.(map[string]any) }

// withoutMergeItem drops Merge PR #698: fh merged it, or it moved on.
func withoutMergeItem(s map[string]any) { s["prItems"] = list(s, "prItems")[1:] }

// withoutApproveSpec drops the Approve spec Stop point of #287.
func withoutApproveSpec(s map[string]any) { s["autopilot"] = list(s, "autopilot")[1:] }

// waitFor waits until the window's output shows text.
func waitFor(t *testing.T, tm *teatest.TestModel, text string) {
	t.Helper()
	teatest.WaitFor(t, tm.Output(), func(b []byte) bool { return strings.Contains(string(b), text) },
		teatest.WithDuration(20*time.Second))
}

// The merge confirm is open when the merge item goes: the y meant for the
// merge must not answer whatever wait now sits where it was. The prompt
// stays, says the wait is gone and takes no key but Esc.
func TestConfirmStaysWhenItsWaitGoes(t *testing.T) {
	api := newFakeAPI(t)
	tm := openAnswers(t, api, 44)
	press(tm, "m")
	tm.Send(edited(t, withoutMergeItem))
	press(tm, "y", "a", "enter")
	waitFor(t, tm, "is gone")
	press(tm, "esc")
	// Nothing is selected now; j selects the first wait, Approve spec.
	press(tm, "j", strings.Repeat("j", 5), "a")
	wantRequest(t, api.next(t), "POST", "/api/inbox/r1/answer", `{"choice":"allow"}`)
	closeWindow(t, tm)
}

// The same for a note: the text typed after the wait went goes nowhere.
func TestNoteStaysWhenItsWaitGoes(t *testing.T) {
	api := newFakeAPI(t)
	tm := openAnswers(t, api, 44)
	press(tm, at(1, "r", "too")...)
	tm.Send(edited(t, withoutApproveSpec))
	press(tm, " vague", "enter")
	waitFor(t, tm, "is gone")
	press(tm, "esc", "j", strings.Repeat("j", 5), "a")
	wantRequest(t, api.next(t), "POST", "/api/inbox/r1/answer", `{"choice":"allow"}`)
	closeWindow(t, tm)
}

// When the selected wait goes, nothing is selected: an answer key then
// answers nothing, rather than the first wait.
func TestSelectionGoesWithItsWait(t *testing.T) {
	api := newFakeAPI(t)
	tm := openAnswers(t, api, 44)
	press(tm, at(1)...)
	tm.Send(edited(t, withoutApproveSpec))
	press(tm, "m", "y") // the first wait is Merge PR #698
	press(tm, "k", strings.Repeat("j", 5), "a")
	wantRequest(t, api.next(t), "POST", "/api/inbox/r1/answer", `{"choice":"allow"}`)
	closeWindow(t, tm)
}

// The merge sends the head commit the confirm showed, even when fh names
// a newer one before the y: fh then refuses it as stale, as it should.
func TestMergeSendsTheHeadItAskedAbout(t *testing.T) {
	api := newFakeAPI(t)
	api.reply("GET /api/prs/merge", http.StatusOK, `{"method":"squash"}`)
	tm := openAnswers(t, api, 44)
	press(tm, "m")
	tm.Send(edited(t, func(s map[string]any) {
		it := object(list(s, "prItems")[0])
		object(it["pr"])["head"] = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
		it["alsoClose"] = false
	}))
	press(tm, "y")
	api.next(t) // GET /api/prs/merge
	wantRequest(t, api.next(t), "POST", "/api/prs/merge",
		`{`+project+`,"number":698,"head":"0a1b2c3d4e5f60718293a4b5c6d7e8f901234567","method":"squash","closeTicket":true}`)
	closeWindow(t, tm)
}

// A merge whose Ticket close failed says so, with gh's message on one
// line, as the app's Merge dialog does.
func TestMergeShowsAFailedClose(t *testing.T) {
	api := newFakeAPI(t)
	api.reply("GET /api/prs/merge", http.StatusOK, `{"method":"squash"}`)
	api.reply("POST /api/prs/merge", http.StatusOK, `{"method":"squash","closeError":"HTTP 403\nResource not accessible"}`)
	tm := openAnswers(t, api, 44)
	press(tm, "m", "y")
	waitFor(t, tm, "stays open")
	requireGolden(t, closeWindow(t, tm))
}

// A PR behind main, or one whose update's checks still run, has no Merge
// key: fh would refuse it.
func TestNoMergeKeyWhileBehind(t *testing.T) {
	for _, hold := range []string{"behind", "updated"} {
		t.Run(hold, func(t *testing.T) {
			api := newFakeAPI(t)
			tm := openAnswers(t, api, 44)
			tm.Send(edited(t, func(s map[string]any) { object(object(list(s, "prItems")[0])["pr"])["merge"] = hold }))
			press(tm, "m", "y", strings.Repeat("j", 6), "a")
			wantRequest(t, api.next(t), "POST", "/api/inbox/r1/answer", `{"choice":"allow"}`)
			if view := closeWindow(t, tm).View(); strings.Contains(view, "[m]erge") {
				t.Fatalf("Merge offered for a PR %s:\n%s", hold, view)
			}
		})
	}
}

// Reopen is offered only for a Session fh can reopen.
func TestNoReopenKeyWhenTheSessionCantReopen(t *testing.T) {
	api := newFakeAPI(t)
	tm := openAnswers(t, api, 44)
	tm.Send(edited(t, func(s map[string]any) { object(list(s, "sessions")[2])["canReopen"] = false }))
	press(tm, at(4, "R", "jj", "a")...)
	wantRequest(t, api.next(t), "POST", "/api/inbox/r1/answer", `{"choice":"allow"}`)
	if view := closeWindow(t, tm).View(); strings.Contains(view, "[R]") {
		t.Fatalf("Reopen offered for a Session that can't reopen:\n%s", view)
	}
}

// A wait fh took the answer for but still lists takes keys again after a
// while, or as soon as a new wait starts under its name.
func TestAnsweredWaitUnlocks(t *testing.T) {
	t.Run("after a while", func(t *testing.T) {
		var clock atomic.Int64
		clock.Store(now.UnixNano())
		api := newFakeAPI(t)
		tm := openAnswersAt(t, api, 44, func() time.Time { return time.Unix(0, clock.Load()).UTC() })
		press(tm, at(4, "R")...)
		api.next(t)
		waitFor(t, tm, "fh took it")
		clock.Store(now.Add(answerLock + time.Second).UnixNano())
		press(tm, "R")
		wantRequest(t, api.next(t), "POST", "/api/sessions/s9/reopen", ``)
		closeWindow(t, tm)
	})
	t.Run("a new wait", func(t *testing.T) {
		api := newFakeAPI(t)
		tm := openAnswers(t, api, 44)
		press(tm, at(4, "R")...)
		api.next(t)
		waitFor(t, tm, "fh took it")
		// The reopened Session ran and exited again: a new wait.
		tm.Send(edited(t, func(s map[string]any) {
			object(list(s, "autopilot")[3])["waitingSince"] = "2026-12-11T11:59:00Z"
		}))
		press(tm, "k", "j", "R") // the new wait sorts later; select it again
		wantRequest(t, api.next(t), "POST", "/api/sessions/s9/reopen", ``)
		closeWindow(t, tm)
	})
}

// A merge wait whose start fh changes without a new wait keeps its lock:
// here the PR item has no waitingSince and takes its start from the
// Feature's Merge Stop point; after the merge the status leaves Merge
// while fh still lists the item, so its start becomes unknown. A second
// m must not offer the merge again.
func TestAnsweredMergeStaysLockedWhenItsStartChanges(t *testing.T) {
	stop := map[string]any{"project": "/repos/fullharness", "feature": "380", "kind": "waiting", "reason": "merge", "skill": "code-review",
		"ticket": "394", "since": "2026-12-11T08:24:00Z", "waitingSince": "2026-12-11T08:24:00Z"}
	noWaitingSince := func(s map[string]any) { delete(object(list(s, "prItems")[0]), "waitingSince") }
	api := newFakeAPI(t)
	api.reply("GET /api/prs/merge", http.StatusOK, `{"method":"squash"}`)
	tm := openAnswersWith(t, api, 44, edited(t, func(s map[string]any) {
		noWaitingSince(s)
		s["autopilot"] = append(list(s, "autopilot"), stop)
	}))
	press(tm, "m", "y")
	api.next(t) // GET /api/prs/merge
	api.next(t) // POST /api/prs/merge
	waitFor(t, tm, "fh took it")
	tm.Send(edited(t, noWaitingSince)) // the Stop point is gone, the item not yet
	press(tm, "m", "y", "k", "a")      // the merge now sorts last; k selects the permission request
	wantRequest(t, api.next(t), "POST", "/api/inbox/r1/answer", `{"choice":"allow"}`)
	closeWindow(t, tm)
}

// Once the lock ends, the item no longer says fh took the answer: its
// keys show again, and the two would contradict each other.
func TestTakenLineGoesWhenTheLockEnds(t *testing.T) {
	var clock atomic.Int64
	clock.Store(now.UnixNano())
	api := newFakeAPI(t)
	tm := openAnswersAt(t, api, 44, func() time.Time { return time.Unix(0, clock.Load()).UTC() })
	press(tm, at(4, "R")...)
	api.next(t)
	waitFor(t, tm, "fh took it")
	clock.Store(now.Add(answerLock + time.Second).UnixNano())
	if view := closeWindow(t, tm).View(); strings.Contains(view, "fh took it") {
		t.Errorf("the item still says fh took the answer after the lock:\n%s", view)
	}
}

// While a prompt is open, the feed's keys (tab, f, o) do nothing to the
// feed: in a note they are text, a confirm takes them as "no", and a
// prompt whose wait went swallows them. After Esc, o opens the followed
// Session again, so the guard is what stopped it.
func TestPromptSwallowsTheFeedKeys(t *testing.T) {
	for _, tc := range []struct {
		name string
		open []string // keys that open the prompt
		gone bool     // the prompt's wait goes before the feed keys
	}{
		{"note", at(1, "r"), false},
		{"confirm", []string{"m"}, false}, // its first key closes it
		{"gone", []string{"m"}, true},
	} {
		feedKeys := []tea.KeyMsg{runes("o"), runes("f"), runes("o"), {Type: tea.KeyTab}}
		if tc.name == "confirm" {
			feedKeys = feedKeys[:1]
		}
		t.Run(tc.name, func(t *testing.T) {
			opened := make(chan string, 10)
			m := newModel(func() time.Time { return now }, nil)
			m.api = fhAPI{find: newFakeAPI(t).find}
			m.open = func(id string) error { opened <- id; return nil }
			tm := teatest.NewTestModel(t, m, teatest.WithInitialTermSize(80, 60))
			tm.Send(connected())
			tm.Send(eventMsg(recorded(t, "answers.json")))
			press(tm, tc.open...)
			if tc.gone {
				tm.Send(edited(t, withoutMergeItem))
				waitFor(t, tm, "is gone")
			}
			for _, k := range feedKeys {
				tm.Send(k)
			}
			if tc.name == "note" {
				waitFor(t, tm, "> ofo▏")
			}
			press(tm, "esc", "o")
			select {
			case <-opened:
			case <-time.After(20 * time.Second):
				t.Fatal("o after Esc opened nothing")
			}
			closeWindow(t, tm)
			select {
			case id := <-opened:
				t.Fatalf("o opened Session %s again: it went to the feed while the prompt was open", id)
			default:
			}
		})
	}
}

func runes(s string) tea.KeyMsg { return tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(s)} }

// An error for a wait that went meanwhile shows under the block.
func TestErrorOfAGoneWaitStays(t *testing.T) {
	api := newFakeAPI(t)
	api.reply("POST /api/autopilot/approve", http.StatusConflict, `{"error":"gh: HTTP 502\nbad gateway"}`)
	tm := openAnswers(t, api, 44)
	press(tm, at(1, "y")...)
	api.next(t)
	waitFor(t, tm, "bad gateway")
	tm.Send(edited(t, withoutApproveSpec))
	view := closeWindow(t, tm).View()
	if !strings.Contains(view, "✗ Approve spec: gh: HTTP 502 bad gateway") {
		t.Fatalf("the error of the gone wait is not shown on one line:\n%s", view)
	}
}
