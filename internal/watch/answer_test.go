package watch

import (
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/exp/teatest"

	"github.com/philipsahli/fullharness/internal/app"
)

// The answer keys of the Waiting for you block (#708). testdata/answers.json
// is a snapshot with one wait of each kind, oldest first: Merge PR #698,
// Approve spec #287, Conflicts with main #382, Screenshot review #313, an
// exited Session #470, an Agent asking #501 and a permission request r1.

// request is one request the window sent to the fake fh.
type request struct {
	method, path, auth string
	body               map[string]any
}

// fakeAPI is fh's HTTP API as the answer keys reach it: it records each
// request and answers with the reply set for its "METHOD path", else 204.
type fakeAPI struct {
	srv     *httptest.Server
	got     chan request
	mu      sync.Mutex
	replies map[string]reply
}

type reply struct {
	status int
	body   string
}

const apiToken = "token-1"

func newFakeAPI(t *testing.T) *fakeAPI {
	t.Helper()
	a := &fakeAPI{got: make(chan request, 10), replies: map[string]reply{}}
	a.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body) // a short body read from a local test server
		var body map[string]any
		_ = json.Unmarshal(b, &body) // no body, or not JSON: body stays nil
		path := r.URL.Path
		if r.URL.RawQuery != "" {
			path += "?" + r.URL.RawQuery
		}
		a.got <- request{method: r.Method, path: path, auth: r.Header.Get("Authorization"), body: body}
		a.mu.Lock()
		rep, ok := a.replies[r.Method+" "+r.URL.Path]
		a.mu.Unlock()
		if !ok {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(rep.status)
		_, _ = io.WriteString(w, rep.body) // the test reads what arrives
	}))
	t.Cleanup(a.srv.Close)
	return a
}

func (a *fakeAPI) reply(route string, status int, body string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.replies[route] = reply{status, body}
}

func (a *fakeAPI) find() (app.Launch, bool) {
	_, port, _ := net.SplitHostPort(a.srv.Listener.Addr().String()) // httptest listens on 127.0.0.1:<port>: it splits
	p, _ := strconv.Atoi(port)                                      // as above: the port is a number
	return app.Launch{PID: 1, Port: p, Token: apiToken}, true
}

// next is the next request the window sent.
func (a *fakeAPI) next(t *testing.T) request {
	t.Helper()
	select {
	case r := <-a.got:
		return r
	case <-time.After(20 * time.Second):
		t.Fatal("the window sent nothing")
		return request{}
	}
}

// openAnswers opens the window on answers.json, h lines high, answering
// to api.
func openAnswers(t *testing.T, api *fakeAPI, h int) *teatest.TestModel {
	t.Helper()
	return openAnswersAt(t, api, h, func() time.Time { return now })
}

// openAnswersAt is openAnswers with the window's clock.
func openAnswersAt(t *testing.T, api *fakeAPI, h int, clock func() time.Time) *teatest.TestModel {
	t.Helper()
	m := newModel(clock, nil)
	m.api = fhAPI{find: api.find}
	tm := teatest.NewTestModel(t, m, teatest.WithInitialTermSize(80, h))
	tm.Send(connected())
	tm.Send(eventMsg(recorded(t, "answers.json")))
	return tm
}

// press sends keys: enter, esc, backspace and ctrl+c by name, any other
// string as typed text.
func press(tm *teatest.TestModel, keys ...string) {
	named := map[string]tea.KeyType{"enter": tea.KeyEnter, "esc": tea.KeyEsc, "backspace": tea.KeyBackspace, "ctrl+c": tea.KeyCtrlC}
	for _, k := range keys {
		if kt, ok := named[k]; ok {
			tm.Send(tea.KeyMsg{Type: kt})
			continue
		}
		tm.Type(k)
	}
}

// at selects the nth wait, counted from 0, then presses keys.
func at(n int, keys ...string) []string {
	return append([]string{strings.Repeat("j", n)}, keys...)
}

// closeWindow quits with ctrl+c, which works while a prompt is open too,
// and returns the model the window ended with.
func closeWindow(t *testing.T, tm *teatest.TestModel) *model {
	t.Helper()
	press(tm, "ctrl+c")
	return tm.FinalModel(t, teatest.WithFinalTimeout(10*time.Second)).(*model)
}

func wantRequest(t *testing.T, got request, method, path, body string) {
	t.Helper()
	var want map[string]any
	if body != "" {
		if err := json.Unmarshal([]byte(body), &want); err != nil {
			t.Fatal(err)
		}
	}
	if got.method != method || got.path != path || !reflect.DeepEqual(got.body, want) {
		t.Fatalf("sent %s %s %v, want %s %s %v", got.method, got.path, got.body, method, path, want)
	}
	if got.auth != "Bearer "+apiToken {
		t.Fatalf("Authorization %q, want the Bearer launch token", got.auth)
	}
}

const project = `"project":"/repos/fullharness"`

// Each answer key calls fh's route for it with the body the app sends.
func TestAnswerKeys(t *testing.T) {
	for _, tc := range []struct {
		name               string
		keys               []string
		method, path, body string
	}{
		{"allow", at(6, "a"), "POST", "/api/inbox/r1/answer", `{"choice":"allow"}`},
		{"deny", at(6, "d"), "POST", "/api/inbox/r1/answer", `{"choice":"deny"}`},
		{"always", at(6, "A"), "POST", "/api/inbox/r1/answer", `{"choice":"always"}`},
		{"approve", at(1, "y"), "POST", "/api/autopilot/approve", `{` + project + `,"feature":"287"}`},
		{"reject", at(1, "r", "too vague", "enter"), "POST", "/api/autopilot/reject", `{` + project + `,"feature":"287","note":"too vague"}`},
		{"looks good", at(3, "g"), "POST", "/api/autopilot/looks-good", `{` + project + `,"feature":"313","ticket":"320"}`},
		{"request changes", at(3, "c", "bigger buttonx", "backspace", "enter"), "POST", "/api/autopilot/request-changes",
			`{` + project + `,"feature":"313","ticket":"320","note":"bigger button"}`},
		{"fix conflicts", at(2, "x"), "POST", "/api/prs/fix-conflicts", `{` + project + `,"number":699}`},
		{"reopen exited", at(4, "R"), "POST", "/api/sessions/s9/reopen", ``},
	} {
		t.Run(tc.name, func(t *testing.T) {
			api := newFakeAPI(t)
			tm := openAnswers(t, api, 44)
			press(tm, tc.keys...)
			wantRequest(t, api.next(t), tc.method, tc.path, tc.body)
			closeWindow(t, tm)
		})
	}
}

// Merge asks y/N; y reads the repo's merge method from fh and merges the
// head commit the PR item named, with Also close as the item offers it.
func TestMergeAfterYes(t *testing.T) {
	api := newFakeAPI(t)
	api.reply("GET /api/prs/merge", http.StatusOK, `{"number":698,"method":"squash","head":"0a1b2c3d4e5f60718293a4b5c6d7e8f901234567"}`)
	api.reply("POST /api/prs/merge", http.StatusOK, `{"method":"squash"}`)
	tm := openAnswers(t, api, 44)
	press(tm, "m", "y")
	wantRequest(t, api.next(t), "GET", "/api/prs/merge?number=698&project=%2Frepos%2Ffullharness", ``)
	wantRequest(t, api.next(t), "POST", "/api/prs/merge",
		`{`+project+`,"number":698,"head":"0a1b2c3d4e5f60718293a4b5c6d7e8f901234567","method":"squash","closeTicket":true}`)
	closeWindow(t, tm)
}

// N, Esc, Enter or any other key closes the merge confirm and sends
// nothing. The allow sent after it must be the first request.
func TestMergeConfirmNoSendsNothing(t *testing.T) {
	for _, no := range []string{"n", "N", "esc", "enter"} {
		t.Run(no, func(t *testing.T) {
			api := newFakeAPI(t)
			tm := openAnswers(t, api, 44)
			press(tm, "m", no)
			press(tm, at(6, "a")...)
			wantRequest(t, api.next(t), "POST", "/api/inbox/r1/answer", `{"choice":"allow"}`)
			view := closeWindow(t, tm).View()
			if strings.Contains(view, "merge…") || strings.Contains(view, "✓ merge") {
				t.Fatalf("the merge shows as answered:\n%s", view)
			}
		})
	}
}

// A second key on a wait already answered sends nothing: fh drops the
// wait with its next message.
func TestSecondAnswerSendsNothing(t *testing.T) {
	api := newFakeAPI(t)
	tm := openAnswers(t, api, 44)
	press(tm, at(1, "y")...)
	wantRequest(t, api.next(t), "POST", "/api/autopilot/approve", `{`+project+`,"feature":"287"}`)
	press(tm, "y", "r")
	press(tm, at(5, "a")...)
	wantRequest(t, api.next(t), "POST", "/api/inbox/r1/answer", `{"choice":"allow"}`)
	if view := closeWindow(t, tm).View(); strings.Contains(view, "Why reject?") {
		t.Fatalf("reject opened its note on an answered wait:\n%s", view)
	}
}

// Esc closes the note and sends nothing; Enter on an empty note sends
// nothing either.
func TestNoteEscSendsNothing(t *testing.T) {
	api := newFakeAPI(t)
	tm := openAnswers(t, api, 44)
	press(tm, at(1, "r", "enter", "too vague", "esc")...)
	press(tm, at(5, "a")...) // from Approve spec down to the permission request
	wantRequest(t, api.next(t), "POST", "/api/inbox/r1/answer", `{"choice":"allow"}`)
	closeWindow(t, tm)
}

// The window with each wait's keys; the first wait is selected.
func TestWindowKeyHints(t *testing.T) {
	m := closeWindow(t, openAnswers(t, newFakeAPI(t), 44))
	requireGolden(t, m)
}

// In a window too low for every wait, the selected one still shows: the
// block starts later and counts the waits above and below.
func TestWindowSelectionScrolls(t *testing.T) {
	tm := openAnswers(t, newFakeAPI(t), 24)
	press(tm, at(4)...)
	requireGolden(t, closeWindow(t, tm))
}

func TestWindowMergeConfirm(t *testing.T) {
	tm := openAnswers(t, newFakeAPI(t), 44)
	press(tm, "m")
	requireGolden(t, closeWindow(t, tm))
}

func TestWindowRejectNote(t *testing.T) {
	tm := openAnswers(t, newFakeAPI(t), 44)
	press(tm, at(1, "r", "too vague")...)
	requireGolden(t, closeWindow(t, tm))
}

// fh's error shows on the item it answered, and the wait stays.
func TestWindowAnswerError(t *testing.T) {
	api := newFakeAPI(t)
	api.reply("POST /api/autopilot/approve", http.StatusConflict, `{"error":"this Spec doesn't wait at Approve spec"}`)
	tm := openAnswers(t, api, 44)
	press(tm, at(1, "y")...)
	api.next(t)
	teatest.WaitFor(t, tm.Output(), func(b []byte) bool {
		return strings.Contains(string(b), "wait at Approve spec")
	}, teatest.WithDuration(20*time.Second))
	requireGolden(t, closeWindow(t, tm))
}
