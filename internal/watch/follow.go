package watch

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"sync"

	"github.com/philipsahli/fullharness/internal/app"
	"github.com/philipsahli/fullharness/internal/autopilot"
)

// The window follows one Autopilot Session at a time (#709): /ws sends it
// the conversation events of that Session only (?session=<id>), and the
// feed shows them. It follows the first Autopilot Session that runs or
// waits, in fh's order of the Now Features, and stays on it while it does,
// unless the user picks another with tab. When the followed one ends, it
// follows the next.

// subscription is the Session whose conversation the client asks /ws for.
// The window sets it on the Bubble Tea goroutine; the client reads it on
// its own.
type subscription struct {
	mu      sync.Mutex
	session string
	// changed gets a value when session changes; the client then connects
	// again with the new one. One pending value is enough: the client
	// reads session after it.
	changed chan struct{}
}

func newSubscription() *subscription {
	return &subscription{changed: make(chan struct{}, 1)}
}

func (s *subscription) set(id string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if id == s.session {
		return
	}
	s.session = id
	select {
	case s.changed <- struct{}{}:
	default: // one is pending already
	}
}

func (s *subscription) get() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.session
}

// errSwitch: the window follows another Session; the client connects
// again at once, without saying the connection dropped.
var errSwitch = errors.New("following another Session")

// watchSwitch adds ?session= to the /ws URL u when the client follows a
// Session, and returns a context that ends with the cause errSwitch once
// the window follows another. stop returns once it no longer watches, so
// the next connection's watch gets every change.
func (c *client) watchSwitch(ctx context.Context, u *string) (_ context.Context, stop func()) {
	if c.sub == nil {
		return ctx, func() {}
	}
	id := c.sub.get()
	*u += "?session=" + url.QueryEscape(id)
	ctx, cancel := context.WithCancelCause(ctx)
	done := make(chan struct{})
	go func() {
		defer close(done)
		for {
			select {
			case <-ctx.Done():
				return
			case <-c.sub.changed:
				if c.sub.get() != id {
					cancel(errSwitch)
					return
				}
			}
		}
	}()
	return ctx, func() { cancel(nil); <-done }
}

// sessionInfo is what the feed needs of a Session summary.
type sessionInfo struct {
	ID        string `json:"id"`
	Project   string `json:"project"`
	Title     string `json:"title"`
	State     string `json:"state"`
	Autopilot bool   `json:"autopilot"`
}

// followable are the Sessions of the Autopilot turns that run or wait in
// the Now Features, in fh's order, each once.
func (s *state) followable() []autopilot.Status {
	var out []autopilot.Status
	seen := map[string]bool{}
	for _, st := range s.nowStatuses() {
		if st.Session == "" || seen[st.Session] ||
			st.Kind != autopilot.StatusRunning && st.Kind != autopilot.StatusWaiting {
			continue
		}
		seen[st.Session] = true
		out = append(out, st)
	}
	return out
}

// sessionURL opens the Session's screen in a browser: /auth sets the
// cookie from the token first, since fh watch may have started fh without
// a tab, then shows to.
func sessionURL(li app.Launch, id string) string {
	q := url.Values{"token": {li.Token}, "to": {"/sessions/" + url.PathEscape(id)}}
	return fmt.Sprintf("http://127.0.0.1:%d/auth?%s", li.Port, q.Encode())
}

// opener returns the window's o key: it opens Session id of the fh that
// find names with open, the browser.
func opener(find func() (app.Launch, bool), open func(url string) error) func(id string) error {
	return func(id string) error {
		li, ok := find()
		if !ok {
			return errNotRunning
		}
		return open(sessionURL(li, id))
	}
}
