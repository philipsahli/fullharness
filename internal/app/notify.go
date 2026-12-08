package app

import (
	"context"
	"fmt"
	"log/slog"
	"os/exec"
	"strings"
	"sync"
	"time"

	"github.com/philipsahli/fullharness/internal/server"
	"github.com/philipsahli/fullharness/internal/session"
)

// notifyEvery limits notifications to one per Session per minute, so ten
// Sessions working in parallel don't flood you (#1, story 50).
const notifyEvery = time.Minute

// Notification is what Options.Notify shows.
type Notification struct {
	// Session is the ID of the Session that started Waiting. A click on the
	// Notification opens it.
	Session string
	// Title is the Session's title.
	Title string
	// Body says what the Session waits for.
	Body string
}

// notifier tells you when a Session starts Waiting: through the open tabs
// as a browser notification, or, with no tab open, as a native macOS
// notification. The macOS app shows them all itself (Options.Notify).
// Nothing for the Session you're looking at.
type notifier struct {
	srv  *server.Server
	log  *slog.Logger
	show func(Notification) error // Options.Notify; nil outside the macOS app
	// osascript runs osascript for a native notification (Options.Osascript).
	osascript func(args ...string) error

	showFailed sync.Once // logs the first Notification the app did not show

	mu   sync.Mutex
	last map[string]time.Time // Session ID → last notification
}

func newNotifier(srv *server.Server, log *slog.Logger, show func(Notification) error, osascript func(args ...string) error) *notifier {
	if osascript == nil {
		osascript = runOsascript
	}
	return &notifier{srv: srv, log: log, show: show, osascript: osascript, last: map[string]time.Time{}}
}

func (n *notifier) enteredWaiting(sum session.Summary, what string, viewed bool) {
	if viewed {
		return
	}
	n.mu.Lock()
	if time.Since(n.last[sum.ID]) < notifyEvery {
		n.mu.Unlock()
		return
	}
	n.last[sum.ID] = time.Now()
	n.mu.Unlock()

	if n.show != nil {
		// Its own goroutine: the first Notification asks macOS for
		// permission and waits for the user's answer.
		go n.throughApp(Notification{Session: sum.ID, Title: sum.Title, Body: what})
		return
	}
	title := "fh: " + sum.Title
	if n.srv.NotifyingTabs() > 0 {
		// Every tab that can shows it with the Session ID as its tag; the
		// browser keeps one notification per tag, so several tabs show it
		// once. A tab without permission would drop it, so without such a
		// tab the notification goes native instead.
		n.srv.Broadcast(map[string]any{"type": "notify", "session": sum.ID, "title": title, "body": what})
		return
	}
	go n.native(sum.ID, title, what)
}

// throughApp hands note to the macOS app.
func (n *notifier) throughApp(note Notification) {
	n.log.Debug("Notification goes to the app", "session", note.Session)
	err := n.show(note)
	if err == nil {
		return
	}
	// Mostly the user refused Notifications in System Settings. That is
	// their choice, so it is said once, not once per Notification. fh goes
	// on asking the app, because the user can allow them at any time.
	n.showFailed.Do(func() {
		n.log.Warn("fh could not show a Notification, and says so only once; if you refused them, allow fh in System Settings > Notifications", "session", note.Session, "err", err)
	})
	n.log.Debug("the app did not show a Notification", "session", note.Session, "err", err)
}

// native shows a macOS notification with osascript.
func (n *notifier) native(session, title, body string) {
	script := "display notification " + appleString(body) + " with title " + appleString(title)
	if err := n.osascript("-e", script); err != nil {
		n.log.Warn("native notification failed", "session", session, "err", err)
	}
}

// osascriptLimit is how long fh lets osascript run: a hung osascript would
// otherwise keep its goroutine forever.
const osascriptLimit = 10 * time.Second

// runOsascript runs the osascript on PATH and kills it after osascriptLimit.
// Its error carries what osascript printed.
func runOsascript(args ...string) error {
	ctx, cancel := context.WithTimeout(context.Background(), osascriptLimit)
	defer cancel()
	out, err := exec.CommandContext(ctx, "osascript", args...).CombinedOutput()
	if err == nil {
		return nil
	}
	if out := strings.TrimSpace(string(out)); out != "" {
		return fmt.Errorf("%w: %s", err, out)
	}
	return err
}

// appleString quotes s as an AppleScript string literal.
func appleString(s string) string {
	return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(s) + `"`
}
