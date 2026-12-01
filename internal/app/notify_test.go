package app_test

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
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

// notifyOnWaiting reads tab's events until Session id starts Waiting, and
// returns the notify event fh sends with it, or nil if none follows. fh
// sends the notification right after the state, so a short wait suffices.
func notifyOnWaiting(t *testing.T, tab *websocket.Conn, id string) map[string]any {
	t.Helper()
	waitState(t, tab, id, "waiting")
	for {
		ev := nextEvent(t, tab, 300*time.Millisecond)
		if ev == nil {
			return nil
		}
		if ev["type"] == "notify" && ev["session"] == id {
			return ev
		}
	}
}

// fakeOsascript puts an osascript first on PATH that appends its arguments
// to a file, and returns a function that waits for them. Each call is one
// printf, so a read never sees part of a call: one line per argument let a
// loaded machine read "-e" alone (#242).
func fakeOsascript(t *testing.T) func() string {
	t.Helper()
	bin := t.TempDir()
	calls := filepath.Join(t.TempDir(), "osascript-calls")
	writeFile(t, filepath.Join(bin, "osascript"), "#!/bin/sh\nprintf '%s\\n' \"$*\" >> \""+calls+"\"\n")
	if err := os.Chmod(filepath.Join(bin, "osascript"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	return func() string {
		// A loaded machine (or CI) can take seconds to end the turn (#220).
		for deadline := time.Now().Add(waitBudget); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
			if b, err := os.ReadFile(calls); err == nil && len(b) > 0 {
				return string(b)
			}
		}
		return ""
	}
}

func TestAFinishedTurnNotifiesThroughATabThatCan(t *testing.T) {
	t.Parallel()
	f := startFhWithAgent(t, script{"default": []any{map[string]any{"say": "done"}}})
	c, _, id, _ := newSessionIn(t, f, "")
	tab := f.connectNotifyingTab(c)
	f.post(c, "/api/sessions/"+id+"/prompt", map[string]string{"text": "go"})

	n := notifyOnWaiting(t, tab, id)

	if n == nil || !strings.Contains(n["body"].(string), "finished") {
		t.Fatalf("notify = %v, want one saying the turn finished", n)
	}
}

func TestAPermissionRequestNotifies(t *testing.T) {
	t.Parallel()
	f := startFhWithAgent(t, askScript(nil))
	c, _, id, _ := newSessionIn(t, f, "")
	tab := f.connectNotifyingTab(c)
	f.post(c, "/api/sessions/"+id+"/prompt", map[string]string{"text": "ask"})

	n := notifyOnWaiting(t, tab, id)

	if n == nil || !strings.Contains(n["body"].(string), "asks to run rm -rf build") {
		t.Fatalf("notify = %v, want one naming the request", n)
	}
}

func TestAtMostOneNotificationPerSessionPerMinute(t *testing.T) {
	t.Parallel()
	f := startFhWithAgent(t, script{"default": []any{map[string]any{"say": "done"}}})
	c, _, id, _ := newSessionIn(t, f, "")
	tab := f.connectNotifyingTab(c)

	f.post(c, "/api/sessions/"+id+"/prompt", map[string]string{"text": "one"})
	if n := notifyOnWaiting(t, tab, id); n == nil {
		t.Fatal("first turn: no notification")
	}
	f.post(c, "/api/sessions/"+id+"/prompt", map[string]string{"text": "two"})
	waitState(t, tab, id, "working")

	if n := notifyOnWaiting(t, tab, id); n != nil {
		t.Fatalf("second turn within the minute notified: %v", n)
	}
}

func TestNoNotificationForTheSessionInView(t *testing.T) {
	t.Parallel()
	f := startFhWithAgent(t, askScript(nil))
	c, _, id, _ := newSessionIn(t, f, "")
	tab := f.connectNotifyingTab(c)
	f.viewing(c, id, "tab-1", true)

	f.post(c, "/api/sessions/"+id+"/prompt", map[string]string{"text": "ask"})

	if n := notifyOnWaiting(t, tab, id); n != nil {
		t.Fatalf("notified for the Session in view: %v", n)
	}
}

func TestATabThatCantNotifyFallsBackToNative(t *testing.T) {
	calls := fakeOsascript(t)
	f := startFhWithAgent(t, script{"default": []any{map[string]any{"say": "done"}}})
	c, tab, id, _ := newSessionIn(t, f, "") // a tab without notification permission
	_ = tab
	f.post(c, "/api/sessions/"+id+"/prompt", map[string]string{"text": "go"})

	got := calls()

	if !strings.Contains(got, "display notification") || !strings.Contains(got, "finished") {
		t.Fatalf("osascript got %q, want a display notification about the finished turn", got)
	}
}

func TestANativeNotificationQuotesTheTitle(t *testing.T) {
	calls := fakeOsascript(t)
	f := startFhWithAgent(t, script{"default": []any{map[string]any{"title": `Fix "login" \ page`}}})
	c, _, id, _ := newSessionIn(t, f, "")
	f.post(c, "/api/sessions/"+id+"/prompt", map[string]string{"text": "go"})

	if want := `with title "fh: Fix \"login\" \\ page"`; !strings.Contains(calls(), want) {
		t.Fatalf("osascript calls don't contain %q", want)
	}
}

// appNotes starts fh the way the macOS app does: with a hook that shows
// Notifications itself. It returns the Notifications the hook got; the hook
// answers each with showErr. A stderr gets fh's log lines, debug included.
func appNotes(t *testing.T, s script, showErr error, stderr io.Writer) (*fh, <-chan app.Notification) {
	t.Helper()
	dir := t.TempDir()
	raw, err := json.Marshal(s)
	if err != nil {
		t.Fatal(err)
	}
	writeConfig(t, dir, fmt.Sprintf("[agents.claude]\ncommand = [%q]\nenv = { FH_FAKE_SCRIPT = %q }\n", fakeAgentBin, raw))
	got := make(chan app.Notification, 8)
	opts := appOptions(dir)
	if stderr != nil {
		opts.Stderr, opts.Verbose = stderr, true
	}
	opts.Notify = func(n app.Notification) error {
		got <- n
		return showErr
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
	f, got := appNotes(t, script{"default": []any{map[string]any{"say": "done"}}}, nil, nil)
	c, _, id, _ := newSessionIn(t, f, "")
	tab := f.connectNotifyingTab(c)
	f.post(c, "/api/sessions/"+id+"/prompt", map[string]string{"text": "go"})

	if n := notifyOnWaiting(t, tab, id); n != nil {
		t.Fatalf("the tab got %v, want the app alone to show the Notification", n)
	}
	n := nextNote(t, got)
	if n.Session != id || n.Title == "" || strings.HasPrefix(n.Title, "fh: ") || !strings.Contains(n.Body, "finished") {
		t.Fatalf("Notification = %+v, want Session %s, its title without \"fh: \", and a body saying the turn finished", n, id)
	}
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
	f, got := appNotes(t, askScript(nil), nil, nil)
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
	f, got := appNotes(t, askScript(nil), nil, nil)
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

// lockedBuffer collects fh's log lines; fh writes them from many goroutines.
type lockedBuffer struct {
	mu sync.Mutex
	b  strings.Builder
}

func (l *lockedBuffer) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

func (l *lockedBuffer) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}

func TestRefusedNotificationsAreLoggedOnceAndFhGoesOn(t *testing.T) {
	t.Parallel()
	var logs lockedBuffer
	f, got := appNotes(t, script{"default": []any{map[string]any{"say": "done"}}}, errors.New("the user refused"), &logs)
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
	for deadline := time.Now().Add(waitBudget); strings.Count(logs.String(), "did not show a Notification") < 2; time.Sleep(20 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("no debug line per Notification in:\n%s", logs.String())
		}
	}
	if n := strings.Count(logs.String(), "fh shows no Notifications"); n != 1 {
		t.Fatalf("the refusal is logged %d times, want once:\n%s", n, logs.String())
	}
}
