package watch

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/exp/teatest"
	"github.com/coder/websocket"

	"github.com/philipsahli/fullharness/internal/app"
	"github.com/philipsahli/fullharness/internal/session"
)

// The feed's golden files are fed testdata/feed.jsonl, recorded from a
// real fh by TestRecordWatchFeed in internal/app: Autopilot runs two
// Projects, shop with two Tickets and notes with one, each turn with tool
// calls, text and a Permission request. The recording holds every
// Session's conversation; the window keeps only the followed one's, as
// /ws?session= would send it.

// feedRecording is the recording's clock and its /ws messages, the
// snapshot first.
func feedRecording(t *testing.T) (time.Time, []eventMsg) {
	t.Helper()
	return recording(t, "feed.jsonl")
}

// recording is the clock and the /ws messages of testdata/name, a
// recording that starts with a "recorded" line.
func recording(t *testing.T, name string) (time.Time, []eventMsg) {
	t.Helper()
	sc := bufio.NewScanner(bytes.NewReader(recorded(t, name)))
	sc.Buffer(nil, 1<<20)
	var at time.Time
	var out []eventMsg
	for sc.Scan() {
		var head struct {
			Type string    `json:"type"`
			At   time.Time `json:"at"`
		}
		if json.Unmarshal(sc.Bytes(), &head) == nil && head.Type == "recorded" {
			at = head.At
			continue
		}
		out = append(out, eventMsg(bytes.Clone(sc.Bytes())))
	}
	if err := sc.Err(); err != nil || at.IsZero() || len(out) == 0 {
		t.Fatalf("testdata/%s: %v, recorded at %v, %d messages", name, err, at, len(out))
	}
	return at, out
}

// untilText is msgs through the first conversation item whose text is
// text.
func untilText(t *testing.T, msgs []eventMsg, text string) []eventMsg {
	t.Helper()
	for i, m := range msgs {
		var ev struct {
			Type string `json:"type"`
			Item struct {
				Text string `json:"text"`
			} `json:"item"`
		}
		if json.Unmarshal(m, &ev) == nil && ev.Type == "item" && ev.Item.Text == text {
			return msgs[:i+1]
		}
	}
	t.Fatalf("the recording has no item %q", text)
	return nil
}

// recordedDetails are the Autopilot Sessions' conversations of the
// recording, as GET /api/sessions/{id} returned them at its end.
func recordedDetails(t *testing.T) map[string]session.Detail {
	t.Helper()
	var out map[string]session.Detail
	if err := json.Unmarshal(recorded(t, "feed-sessions.json"), &out); err != nil {
		t.Fatal(err)
	}
	return out
}

// feedWindow is a window of w×h on the recording's clock, 2 s after it
// began, that records what it subscribes to and opens.
type feedWindow struct {
	m      *model
	tm     *teatest.TestModel
	subs   []string
	opened chan string
}

func newFeedWindow(t *testing.T, w, h int) *feedWindow {
	t.Helper()
	at, _ := feedRecording(t)
	fw := &feedWindow{opened: make(chan string, 10)}
	fw.m = newModel(func() time.Time { return at.Add(2 * time.Second) }, nil)
	// Each subscription changes, so the client would connect again, and
	// the new connection's snapshot would fetch the conversation.
	fw.m.subscribe = func(id string) bool { fw.subs = append(fw.subs, id); return true }
	fw.m.open = func(id string) error { fw.opened <- id; return nil }
	fw.tm = teatest.NewTestModel(t, fw.m, teatest.WithInitialTermSize(w, h))
	fw.tm.Send(connected())
	return fw
}

func (fw *feedWindow) send(msgs ...eventMsg) {
	for _, m := range msgs {
		fw.tm.Send(m)
	}
}

// done quits the window and returns the model it ended with.
func (fw *feedWindow) done(t *testing.T) *model {
	t.Helper()
	fw.tm.Type("q")
	return fw.tm.FinalModel(t, teatest.WithFinalTimeout(10*time.Second)).(*model)
}

// firstTurn is the recording up to the first "Opened a PR.": both
// Projects' first Autopilot Sessions run.
func firstTurn(t *testing.T) []eventMsg {
	t.Helper()
	_, msgs := feedRecording(t)
	return untilText(t, msgs, "Opened a PR.")
}

// The window follows the first Autopilot Session that runs and shows its
// tool calls and text under the status changes and waits.
func TestFeedFollowing(t *testing.T) {
	fw := newFeedWindow(t, 100, 40)
	fw.send(firstTurn(t)...)
	m := fw.done(t)
	requireGolden(t, m)
	if len(fw.subs) == 0 || fw.subs[len(fw.subs)-1] != m.fd.following || m.fd.following == "" {
		t.Errorf("subscribed to %v, following %q: want the followed Session last", fw.subs, m.fd.following)
	}
}

// tab follows the other Session that runs; the client asks /ws for it.
func TestFeedSwitched(t *testing.T) {
	fw := newFeedWindow(t, 100, 40)
	fw.send(firstTurn(t)...)
	fw.tm.Send(tea.KeyMsg{Type: tea.KeyTab})
	m := fw.done(t)
	requireGolden(t, m)
	if len(fw.subs) != 2 || fw.subs[0] == fw.subs[1] || m.fd.following != fw.subs[1] {
		t.Errorf("subscribed to %v, following %q: want the first Session, then the other", fw.subs, m.fd.following)
	}
}

// f hides the Session's lines; the status changes and waits stay.
func TestFeedHidden(t *testing.T) {
	fw := newFeedWindow(t, 100, 40)
	fw.send(firstTurn(t)...)
	fw.tm.Type("f")
	requireGolden(t, fw.done(t))
}

// A narrow window cuts each line and shows the time without seconds.
func TestFeedNarrow(t *testing.T) {
	fw := newFeedWindow(t, 50, 30)
	fw.send(firstTurn(t)...)
	requireGolden(t, fw.done(t))
}

// When the followed Session's turn ends, the window follows the next
// Autopilot Session: here shop's second Ticket.
func TestFeedFollowsTheNextSession(t *testing.T) {
	_, msgs := feedRecording(t)
	fw := newFeedWindow(t, 100, 50)
	fw.send(msgs...)
	m := fw.done(t)
	requireGolden(t, m)
	var last string
	for _, st := range m.st.followable() {
		last = st.Session
	}
	if last == "" || m.fd.following != last || fw.subs[len(fw.subs)-1] != last || len(fw.subs) < 2 {
		t.Errorf("subscribed to %v, following %q: want the Session that runs last, %q", fw.subs, m.fd.following, last)
	}
}

// o opens the followed Session; the browser is faked.
func TestFeedOpensTheFollowedSession(t *testing.T) {
	fw := newFeedWindow(t, 100, 40)
	fw.send(firstTurn(t)...)
	fw.tm.Type("o")
	var opened string
	select {
	case opened = <-fw.opened:
	case <-time.After(20 * time.Second):
		t.Fatal("o opened nothing")
	}
	if m := fw.done(t); opened != m.fd.following || opened == "" {
		t.Errorf("opened %q, want the followed Session %q", opened, m.fd.following)
	}
}

// A Session the feed starts to follow has said things before: the feed
// shows its last lines from its Detail, after the line that says it
// follows it. Here /ws already sends that Session's events, so the window
// fetches the Detail at once; after a new connection its snapshot does.
//
// The recorded Details are from the end of the run, so the golden file
// shows each Session's whole turn before the waits that came during it.
// It calls Update itself rather than through teatest, so it can run the
// fetch the key starts and hand its answer back before it reads the view.
func TestFeedShowsWhatTheFollowedSessionSaidBefore(t *testing.T) {
	details := recordedDetails(t)
	at, _ := feedRecording(t)
	m := newModel(func() time.Time { return at.Add(2 * time.Second) }, nil)
	m.w, m.h = 100, 40
	m.subscribe = func(string) bool { return false }
	var fetched []string
	m.detail = func(id string) (session.Detail, error) {
		fetched = append(fetched, id)
		d, ok := details[id]
		if !ok {
			return d, errors.New("no such Session")
		}
		return d, nil
	}
	// run hands msg to the window, then the answer of each command it
	// starts, as Bubble Tea would.
	run := func(msg tea.Msg) {
		for msg != nil {
			_, cmd := m.Update(msg)
			msg = nil
			if cmd != nil {
				msg = cmd()
			}
		}
	}
	run(connected())
	for _, msg := range firstTurn(t) {
		run(msg)
	}
	run(tea.KeyMsg{Type: tea.KeyTab})
	if len(fetched) != 2 || fetched[1] != m.fd.following {
		t.Errorf("fetched %v, following %q: want the first Session's conversation, then the other's", fetched, m.fd.following)
	}
	requireGolden(t, m)
}

// The connection drops while the followed Session goes on; after the
// reconnect, its Detail holds what it said meanwhile. Those lines go
// after the Session's last line in the feed, not right after the follow
// line above the older ones: the Session's lines stay in its order.
//
// The window follows the first Session of the recording live until both
// Sessions wait on their Permission requests, then misses the rest of its
// turn. The reconnect's snapshot would fetch the Detail (observe); the
// test hands the fetch's answer, the recorded Detail, to the window.
func TestFeedAfterAReconnectKeepsTheSessionsOrder(t *testing.T) {
	details := recordedDetails(t)
	at, msgs := feedRecording(t)
	m := newModel(func() time.Time { return at.Add(2 * time.Second) }, nil)
	m.w, m.h = 100, 40
	m.subscribe = func(string) bool { return true }
	update := func(msg tea.Msg) {
		if _, cmd := m.Update(msg); cmd != nil {
			t.Fatalf("%T started a command; the test hands answers in itself", msg)
		}
	}
	update(connected())
	inboxes := 0
	for _, msg := range msgs {
		update(msg)
		var ev struct{ Type string }
		if json.Unmarshal(msg, &ev) == nil && ev.Type == "inbox" {
			if inboxes++; inboxes == 2 { // both requests listed
				break
			}
		}
	}
	id := m.fd.following
	d, ok := details[id]
	if !ok {
		t.Fatalf("following %q, which the recording has no Detail of", id)
	}
	update(detailMsg{id: id, detail: d})

	var want, got []string
	for _, it := range d.Transcript {
		if line := itemLine(it); line != "" {
			want = append(want, line)
		}
	}
	for _, e := range m.fd.entries {
		if e.kind == entrySession {
			got = append(got, e.text)
		}
	}
	if !slices.Equal(got, want) {
		t.Errorf("the Session's lines:\n%s\nwant its conversation's order:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

// A long message in chunks keeps its line's start and stops growing it:
// the line shows only what fits the window.
func TestFeedLongMessageStopsGrowingItsLine(t *testing.T) {
	at, _ := feedRecording(t)
	m := newModel(func() time.Time { return at.Add(2 * time.Second) }, nil)
	m.subscribe = func(string) bool { return true }
	m.Update(connected())
	for _, msg := range firstTurn(t) {
		m.Update(msg)
	}
	id := m.fd.following
	for i := range 2000 {
		b, err := json.Marshal(map[string]any{"type": "chunk", "session": id, "seq": 1000 + i, "index": 99, "text": "word "})
		if err != nil {
			t.Fatal(err)
		}
		m.Update(eventMsg(b))
	}
	e := m.fd.items[itemKey{id, 99}]
	if e == nil || !strings.HasPrefix(e.text, "  » word word") || len(e.agent) > agentCap+len("word ") {
		t.Fatalf("the long message's entry: %+v", e)
	}
}

// The URL o opens signs the browser in with the launch token, then shows
// the Session's screen (/auth?to=, tested in internal/app).
func TestOpenerOpensTheSessionsScreen(t *testing.T) {
	var got string
	open := opener(func() (app.Launch, bool) { return app.Launch{Port: 4815, Token: "tok en"}, true },
		func(u string) error { got = u; return nil })
	if err := open("abc12"); err != nil {
		t.Fatal(err)
	}
	if want := "http://127.0.0.1:4815/auth?to=%2Fsessions%2Fabc12&token=tok+en"; got != want {
		t.Errorf("opened %q, want %q", got, want)
	}
	none := opener(func() (app.Launch, bool) { return app.Launch{}, false }, func(string) error {
		t.Fatal("opened a URL with no fh running")
		return nil
	})
	if err := none("abc12"); err == nil {
		t.Error("no error with no fh running")
	}
}

// fhFollowing serves /ws like fh: a snapshot on each connection. It sends
// the ?session= of each connection to sessions.
func fhFollowing(t *testing.T) (app.Launch, <-chan string) {
	t.Helper()
	sessions := make(chan string, 10)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !r.URL.Query().Has("session") {
			t.Errorf("connected without ?session=: %s", r.URL)
		}
		sessions <- r.URL.Query().Get("session")
		conn, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer func() { _ = conn.CloseNow() }() // done either way
		if conn.Write(r.Context(), websocket.MessageText, []byte(`{"type":"snapshot","launch":"l1"}`)) != nil {
			return
		}
		<-conn.CloseRead(r.Context()).Done()
	}))
	t.Cleanup(srv.Close)
	return app.Launch{Port: portOf(srv), Token: "t"}, sessions
}

// Following another Session connects again with its ?session=, and the
// window hears of no drop: the header stays connected.
func TestClientConnectsAgainForAnotherSession(t *testing.T) {
	ep, sessions := fhFollowing(t)
	sub := newSubscription()
	msgs := make(chan tea.Msg, 100)
	ctx, cancel := context.WithCancel(context.Background())
	var wg sync.WaitGroup
	wg.Add(1)
	t.Cleanup(func() { cancel(); wg.Wait() })
	c := &client{find: func() (app.Launch, bool) { return ep, true }, retry: time.Hour, sub: sub}
	go func() { defer wg.Done(); c.follow(ctx, func(m tea.Msg) { msgs <- m }) }()

	if got := nextSession(t, sessions); got != "" {
		t.Fatalf("first connection follows %q, want none yet", got)
	}
	wantConn(t, msgs, stateConnected)
	wantSnapshot(t, msgs, "l1")

	sub.set("abc12")
	if got := nextSession(t, sessions); got != "abc12" {
		t.Fatalf("second connection follows %q, want abc12", got)
	}
	wantConn(t, msgs, stateConnected)
	wantSnapshot(t, msgs, "l1")
}

// nextSession is the ?session= of the client's next connection.
func nextSession(t *testing.T, sessions <-chan string) string {
	t.Helper()
	select {
	case got := <-sessions:
		return got
	case <-time.After(20 * time.Second):
		t.Fatal("the client didn't connect")
		return ""
	}
}
