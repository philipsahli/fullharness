package app_test

import (
	"errors"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/philipsahli/fullharness/internal/app"
)

// connectNotifyingTab opens an event channel the way a tab with browser
// notification permission does.
func (f *fh) connectNotifyingTab(c *http.Client) *websocket.Conn {
	f.t.Helper()
	conn, status, err := f.dialWSPath(c, f.origin(), "/ws?notify=1")
	if err != nil {
		f.t.Fatalf("dial: status %d: %v", status, err)
	}
	if ev := readEvent(f.t, conn); ev["type"] != "snapshot" {
		f.t.Fatalf("first event %v, want snapshot", ev["type"])
	}
	return conn
}

// waitNotify reads tab's events until fh notifies about Session id, and
// returns that notify event.
func waitNotify(t *testing.T, tab *websocket.Conn, id string) map[string]any {
	t.Helper()
	deadline := time.Now().Add(waitBudget)
	for time.Now().Before(deadline) {
		ev := nextEvent(t, tab, time.Until(deadline))
		if ev == nil {
			break
		}
		if ev["type"] == "notify" && ev["session"] == id {
			return ev
		}
	}
	t.Fatalf("no notification about Session %s", id)
	return nil
}

// noNotifyUntil reads tab's events until until returns true for one, and
// fails if fh notifies about Session id before it. fh sends the notify event
// before any later state of the Session (session.publish), so a state the
// test makes after Waiting proves no notification came, without a timer.
func noNotifyUntil(t *testing.T, tab *websocket.Conn, id string, until func(ev map[string]any) bool) {
	t.Helper()
	deadline := time.Now().Add(waitBudget)
	for time.Now().Before(deadline) {
		ev := nextEvent(t, tab, time.Until(deadline))
		if ev == nil {
			break
		}
		if ev["type"] == "notify" && ev["session"] == id {
			t.Fatalf("fh notified: %v", ev)
		}
		if until(ev) {
			return
		}
	}
	t.Fatalf("the event the test waits for never came")
}

// stateOf returns the state of Session id if ev is a summary of it.
func stateOf(ev map[string]any, id string) string {
	if s, _ := ev["session"].(map[string]any); ev["type"] == "session" && s["id"] == id {
		state, _ := s["state"].(string)
		return state
	}
	return ""
}

// fhWithOsascriptHook starts fh outside the macOS app with a hook in place
// of osascript. It returns the arguments of each osascript call, sent at the
// moment fh decides to show a native notification. The real osascript, which
// fh kills after a time limit, never runs, so a loaded machine can't lose the
// call (#269).
func fhWithOsascriptHook(t *testing.T, s script) (*fh, <-chan []string) {
	t.Helper()
	calls := make(chan []string, 8)
	opts := appOptions(agentDir(t, s))
	opts.Osascript = func(args ...string) error {
		calls <- args
		return nil
	}
	return startFhWith(t, opts), calls
}

// nextOsascript waits for fh's next osascript call and returns its arguments
// as one line. Without a call it fails with fh's log, which says why fh did
// not notify.
func nextOsascript(t *testing.T, f *fh, calls <-chan []string) string {
	t.Helper()
	select {
	case args := <-calls:
		return strings.Join(args, " ")
	case <-time.After(waitBudget):
		t.Fatalf("fh ran no osascript; fh.log:\n%s", readFile(t, filepath.Join(f.opts.Dir, "fh.log")))
		return ""
	}
}

func TestAFinishedTurnNotifiesThroughATabThatCan(t *testing.T) {
	t.Parallel()
	f := startFhWithAgent(t, script{"default": []any{map[string]any{"say": "done"}}})
	c, _, id, _ := newSessionIn(t, f, "")
	tab := f.connectNotifyingTab(c)
	f.post(c, "/api/sessions/"+id+"/prompt", map[string]string{"text": "go"})

	n := waitNotify(t, tab, id)

	if !strings.Contains(n["body"].(string), "finished") {
		t.Fatalf("notify = %v, want one saying the turn finished", n)
	}
}

func TestAPermissionRequestNotifies(t *testing.T) {
	t.Parallel()
	f := startFhWithAgent(t, askScript(nil))
	c, _, id, _ := newSessionIn(t, f, "")
	tab := f.connectNotifyingTab(c)
	f.post(c, "/api/sessions/"+id+"/prompt", map[string]string{"text": "ask"})

	n := waitNotify(t, tab, id)

	if !strings.Contains(n["body"].(string), "asks to run rm -rf build") {
		t.Fatalf("notify = %v, want one naming the request", n)
	}
}

func TestAtMostOneNotificationPerSessionPerMinute(t *testing.T) {
	t.Parallel()
	f := startFhWithAgent(t, script{"default": []any{map[string]any{"say": "done"}}})
	c, _, id, _ := newSessionIn(t, f, "")
	tab := f.connectNotifyingTab(c)

	f.post(c, "/api/sessions/"+id+"/prompt", map[string]string{"text": "one"})
	waitNotify(t, tab, id)
	f.post(c, "/api/sessions/"+id+"/prompt", map[string]string{"text": "two"})
	waitState(t, tab, id, "working")
	waitState(t, tab, id, "waiting")

	// Looking at the Session makes it Idle, a later state: a notification
	// for the second turn would come before it.
	f.viewing(c, id, "tab-1", true)
	noNotifyUntil(t, tab, id, func(ev map[string]any) bool { return stateOf(ev, id) == "idle" })
}

func TestNoNotificationForTheSessionInView(t *testing.T) {
	t.Parallel()
	f := startFhWithAgent(t, askScript(nil))
	c, _, id, _ := newSessionIn(t, f, "")
	tab := f.connectNotifyingTab(c)
	f.viewing(c, id, "tab-1", true)

	f.post(c, "/api/sessions/"+id+"/prompt", map[string]string{"text": "ask"})

	// The answer to the request moves the Session on from Waiting, a later
	// state: a notification would come before it.
	var req map[string]any
	waiting := false
	noNotifyUntil(t, tab, id, func(ev map[string]any) bool {
		if ev["type"] == "inbox" {
			if list := objects(t, ev, "inbox"); len(list) == 1 {
				req = list[0]
			}
		}
		waiting = waiting || stateOf(ev, id) == "waiting"
		return waiting && req != nil
	})
	if status, body := f.answer(c, req["id"].(string), "allow"); status != http.StatusNoContent {
		t.Fatalf("answer: %d %v", status, body)
	}
	noNotifyUntil(t, tab, id, func(ev map[string]any) bool {
		state := stateOf(ev, id)
		return state != "" && state != "waiting"
	})
}

func TestATabThatCantNotifyFallsBackToNative(t *testing.T) {
	t.Parallel()
	f, calls := fhWithOsascriptHook(t, script{"default": []any{map[string]any{"say": "done"}}})
	c, _, id, _ := newSessionIn(t, f, "") // a tab without notification permission
	f.post(c, "/api/sessions/"+id+"/prompt", map[string]string{"text": "go"})

	got := nextOsascript(t, f, calls)

	if !strings.Contains(got, "display notification") || !strings.Contains(got, "finished") {
		t.Fatalf("osascript got %q, want a display notification about the finished turn", got)
	}
}

func TestANativeNotificationQuotesTheTitle(t *testing.T) {
	t.Parallel()
	f, calls := fhWithOsascriptHook(t, script{"default": []any{map[string]any{"title": `Fix "login" \ page`}}})
	c, _, id, _ := newSessionIn(t, f, "")
	f.post(c, "/api/sessions/"+id+"/prompt", map[string]string{"text": "go"})

	if got, want := nextOsascript(t, f, calls), `with title "fh: Fix \"login\" \\ page"`; !strings.Contains(got, want) {
		t.Fatalf("osascript got %q, want it to contain %q", got, want)
	}
}

// appNotes starts fh the way the macOS app does: with a hook that shows
// Notifications itself. It returns the Notifications the hook got; the hook
// answers each with showErr. set changes the launch's other options.
func appNotes(t *testing.T, s script, showErr error, set ...func(*app.Options)) (*fh, <-chan app.Notification) {
	t.Helper()
	got := make(chan app.Notification, 8)
	opts := appOptions(agentDir(t, s))
	opts.Notify = func(n app.Notification) error {
		got <- n
		return showErr
	}
	for _, f := range set {
		f(&opts)
	}
	return startFhWith(t, opts), got
}

// nextNote waits for the next Notification the app's hook got.
func nextNote(t *testing.T, got <-chan app.Notification) app.Notification {
	t.Helper()
	select {
	case n := <-got:
		return n
	case <-time.After(waitBudget):
		t.Fatal("no Notification reached the app")
		return app.Notification{}
	}
}

func TestTheAppShowsNotificationsItselfAlsoWithATabThatCan(t *testing.T) {
	t.Parallel()
	f, got := appNotes(t, script{"default": []any{map[string]any{"say": "done"}}}, nil)
	c, _, id, _ := newSessionIn(t, f, "")
	tab := f.connectNotifyingTab(c)
	f.post(c, "/api/sessions/"+id+"/prompt", map[string]string{"text": "go"})

	n := nextNote(t, got)
	if n.Session != id || n.Title == "" || strings.HasPrefix(n.Title, "fh: ") || !strings.Contains(n.Body, "finished") {
		t.Fatalf("Notification = %+v, want Session %s, its title without \"fh: \", and a body saying the turn finished", n, id)
	}
	// fh picks the app or the tabs before the app's hook runs, so a notify
	// event for the tab would be on its way by now. Looking at the Session
	// makes it Idle, an event that comes after: no notify event before that
	// one means fh sent none.
	f.viewing(c, id, "tab-1", true)
	noNotifyUntil(t, tab, id, func(ev map[string]any) bool { return stateOf(ev, id) == "idle" })
}

// anotherSession starts a second Session, in a Project of its own.
func anotherSession(t *testing.T, f *fh, c *http.Client, tab *websocket.Conn) string {
	t.Helper()
	repo := realPath(t, newRepo(t, t.TempDir(), "site"))
	f.addProject(c, repo)
	id := f.startSession(c, map[string]any{"project": repo, "worktree": repo, "agent": "claude"})
	waitState(t, tab, id, "idle")
	return id
}

// The window says it stopped looking when it hides, as a tab does when
// another tab covers it (web/src/Sessions.tsx).
func TestAHiddenWindowDoesNotCountAsLookingAtTheSession(t *testing.T) {
	t.Parallel()
	f, got := appNotes(t, askScript(nil), nil)
	c, _, id, _ := newSessionIn(t, f, "")
	f.viewing(c, id, "window", true)
	f.viewing(c, id, "window", false) // the window hides

	f.post(c, "/api/sessions/"+id+"/prompt", map[string]string{"text": "ask"})

	if n := nextNote(t, got); n.Session != id || !strings.Contains(n.Body, "asks to run rm -rf build") {
		t.Fatalf("Notification = %+v, want one for Session %s naming the request", n, id)
	}
}

func TestTheAppShowsNoNotificationForTheSessionInView(t *testing.T) {
	t.Parallel()
	f, got := appNotes(t, askScript(nil), nil)
	c, tab, viewed, _ := newSessionIn(t, f, "")
	other := anotherSession(t, f, c, tab)
	f.viewing(c, viewed, "window", true)

	// The viewed Session waits first, so its Notification would come first.
	f.post(c, "/api/sessions/"+viewed+"/prompt", map[string]string{"text": "ask"})
	waitState(t, tab, viewed, "waiting")
	f.post(c, "/api/sessions/"+other+"/prompt", map[string]string{"text": "ask"})

	if n := nextNote(t, got); n.Session != other {
		t.Fatalf("first Notification is for Session %s, want only the one nobody looks at (%s)", n.Session, other)
	}
}

// notificationLog passes on fh's log lines about Notifications. slog writes
// one line per call.
type notificationLog chan string

func (l notificationLog) Write(p []byte) (int, error) {
	if strings.Contains(string(p), "Notification") {
		l <- string(p)
	}
	return len(p), nil
}

func TestRefusedNotificationsAreLoggedOnceAndFhGoesOn(t *testing.T) {
	t.Parallel()
	logs := make(notificationLog, 64)
	f, got := appNotes(t, script{"default": []any{map[string]any{"say": "done"}}}, errors.New("the user refused"), func(o *app.Options) {
		o.Stderr, o.Verbose = logs, true
	})
	c, tab, first, _ := newSessionIn(t, f, "")
	second := anotherSession(t, f, c, tab)

	for _, id := range []string{first, second} {
		f.post(c, "/api/sessions/"+id+"/prompt", map[string]string{"text": "go"})
		if n := nextNote(t, got); n.Session != id {
			t.Fatalf("Notification for Session %s, want %s: fh must go on asking the app", n.Session, id)
		}
	}

	// Every Notification the app did not show leaves a debug line, written
	// after the line that is logged once; two of them mean both are through.
	var said, dropped int
	for dropped < 2 {
		select {
		case line := <-logs:
			if strings.Contains(line, "fh could not show a Notification") {
				said++
			}
			if strings.Contains(line, "did not show a Notification") {
				dropped++
			}
		case <-time.After(waitBudget):
			t.Fatalf("%d debug lines for 2 Notifications the app did not show", dropped)
		}
	}
	if said != 1 {
		t.Fatalf("the refusal is logged %d times, want once", said)
	}
}
