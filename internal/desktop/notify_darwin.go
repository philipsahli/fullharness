//go:build darwin && app

package desktop

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"sync"

	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/services/notifications"

	"github.com/philipsahli/fullharness/internal/app"
)

// notificationCentre shows Notifications through macOS's notification centre, so they
// carry fh's name and icon and a click comes back to fh. osascript, which
// the CLI uses, shows them under Script Editor's name and gets no click.
type notificationCentre struct {
	svc *notifications.NotificationService
	// asking is held while macOS asks the user to allow Notifications.
	asking sync.Mutex
}

// announceWindow runs in the window after every page load, after markWindow.
//
// The event tells the page that the mark is there now: the page has rendered
// before, and hides "Turn on notifications" once it knows
// (web/src/appWindow.ts).
//
// The message is what Wails' own script sends when it has loaded. fh's page
// has no such script, and until that message arrives Wails keeps every
// window.ExecJS call in a queue and never runs it (webview_window.go in
// Wails v3.1.0: ExecJS and "wails:runtime:ready"). A click on a
// Notification needs ExecJS to tell the page which Session to show.
const announceWindow = `window.dispatchEvent(new Event("fh:window"));` +
	`window.webkit.messageHandlers.external.postMessage("wails:runtime:ready");`

// notifyThroughApp makes fh show its Notifications through macOS's
// notification centre. It returns nil, and leaves opts alone, when fh does
// not run from an app bundle (a bare binary built with the tag): the
// notification centre knows an app by its bundle identifier, and asking it
// without one ends the process. fh then notifies as the CLI does.
//
// The service is started here and not as a Wails service: Wails ends the app
// when a service fails to start, and fh has to know before app.Start whether
// it shows Notifications itself.
func notifyThroughApp(opts *app.Options) *notificationCentre {
	svc := notifications.New()
	if err := svc.ServiceStartup(context.Background(), application.ServiceOptions{}); err != nil {
		fmt.Fprintf(os.Stderr, "fh: Notifications come from osascript, not from the app: %v\n", err)
		return nil
	}
	n := &notificationCentre{svc: svc}
	opts.Notify = n.show
	return n
}

// show is app.Options.Notify. The first call asks the user for permission
// and waits for the answer, up to three minutes (Wails' limit).
func (n *notificationCentre) show(note app.Notification) error {
	allowed, err := n.svc.CheckNotificationAuthorization()
	if err != nil {
		return err
	}
	if !allowed {
		// macOS shows its question once. A Notification that comes while
		// it is open is dropped, not kept for minutes and shown late.
		if !n.asking.TryLock() {
			return nil
		}
		// macOS asks once per app. After a refusal, and also after fh
		// quit while the question was open, this fails at once with
		// "Notifications are not allowed for this application" (seen on
		// macOS 26.7); the user then allows fh in System Settings.
		allowed, err = n.svc.RequestNotificationAuthorization()
		n.asking.Unlock()
		if err != nil {
			return err
		}
		if !allowed {
			return errors.New("macOS does not allow Notifications from fh")
		}
	}
	title := note.Title
	if title == "" {
		title = "Session" // Wails refuses an empty title
	}
	// The Session ID as identifier: a newer Notification of the same
	// Session replaces the older one, and the click says which Session.
	return n.svc.SendNotification(notifications.NotificationOptions{ID: note.Session, Title: title, Body: note.Body})
}

// onClick calls open with the Session ID when the user clicks a Notification.
func (n *notificationCentre) onClick(open func(session string)) {
	if n == nil {
		return
	}
	n.svc.OnNotificationResponse(func(r notifications.NotificationResult) {
		// An error means Wails could not read macOS's answer, so there is
		// no Session to open; the user opens it from the window instead.
		if r.Error != nil || r.Response.ActionIdentifier != notifications.DefaultActionIdentifier {
			return
		}
		// macOS calls this on the main thread, and showing the window
		// waits for the main thread.
		go open(r.Response.ID)
	})
}

// openSessionJS is the script that tells the page to show a Session
// (web/src/appWindow.ts). The ID goes in as a JSON string, so its text
// can't change the script.
func openSessionJS(session string) string {
	id, _ := json.Marshal(session) // a string always encodes
	return `window.dispatchEvent(new CustomEvent("fh:open-session", {detail: ` + string(id) + `}));`
}
