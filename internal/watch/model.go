package watch

import (
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/philipsahli/fullharness/internal/session"
)

// eventMsg is one message from fh, as read: the body of GET /api/state or
// one /ws message.
type eventMsg []byte

// connState is how the window stands with fh.
type connState int

const (
	// stateConnecting: before the first connection.
	stateConnecting connState = iota
	stateConnected
	// stateDisconnected: the connection dropped; the window still shows
	// the last state fh sent.
	stateDisconnected
	// stateReconnecting: the window tries to connect again.
	stateReconnecting
)

// connMsg says the connection changed. at is when it dropped, for
// stateDisconnected and stateReconnecting.
type connMsg struct {
	state   connState
	port    int
	attempt int
	err     string
	at      time.Time
}

// tickMsg redraws the window each second, so the waited times count on.
type tickMsg time.Time

// model is the Watch window. Only its answer keys change fh (answer.go).
type model struct {
	now  func() time.Time
	bell func()
	api  fhAPI
	ans  answers
	// For the feed (feed.go, follow.go), each nil does nothing: subscribe
	// asks /ws for one Session's conversation and says whether that
	// changed, detail reads a Session's conversation, open opens a
	// Session in the browser.
	subscribe func(id string) bool
	detail    func(id string) (session.Detail, error)
	open      func(id string) error
	fd        feed

	w, h int
	conn connMsg
	st   state
	// seen are the keys of the waits listed last; a wait not among them
	// rings the bell. Nil until the first snapshot: the waits listed when
	// the window opens ring nothing.
	seen map[string]bool
}

// newModel returns the window. bell rings the terminal bell; nil rings
// nothing.
func newModel(now func() time.Time, bell func()) *model {
	if bell == nil {
		bell = func() {}
	}
	return &model{now: now, bell: bell, w: 80, h: 24}
}

func tick() tea.Cmd {
	return tea.Tick(time.Second, func(t time.Time) tea.Msg { return tickMsg(t) })
}

func (m *model) Init() tea.Cmd { return tick() }

func (m *model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.KeyMsg:
		// Answer keys first: an open prompt takes every key, the feed's
		// tab, f and o too.
		if cmd, ok := m.answerKey(msg); ok {
			return m, cmd
		}
		// q and ctrl+c close the window; fh runs on.
		switch msg.String() {
		case "q", "ctrl+c":
			return m, tea.Quit
		case "tab", "f", "o":
			return m, m.feedKey(msg.String())
		}
	case feedMsg:
		m.feedUpdate(msg)
	case tea.WindowSizeMsg:
		m.w, m.h = msg.Width, msg.Height
	case tickMsg:
		return m, tick()
	case connMsg:
		m.conn = msg
	case eventMsg:
		if m.st.apply(msg) {
			m.ringForNewWaits()
			m.trackWaits()
		}
		return m, m.observe(msg)
	case answeredMsg:
		m.answered(msg)
	}
	return m, nil
}

// ringForNewWaits rings the bell once for each wait that wasn't listed
// before this message.
func (m *model) ringForNewWaits() {
	if m.st.launch == "" {
		return // no snapshot yet: nothing to compare with
	}
	keys := map[string]bool{}
	for _, w := range m.st.waits() {
		keys[w.key] = true
		if m.seen != nil && !m.seen[w.key] {
			m.bell()
		}
	}
	m.seen = keys
}
