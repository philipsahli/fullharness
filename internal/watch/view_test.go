package watch

import (
	"bufio"
	"bytes"
	"os"
	"path/filepath"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
	"github.com/charmbracelet/x/exp/golden"
	"github.com/charmbracelet/x/exp/teatest"
)

// The golden files in testdata are the window as the user reads it, fed
// a recorded GET /api/state body (testdata/state.json) and /ws messages
// (testdata/ws.jsonl). Run go test ./internal/watch/ -update after a
// deliberate change to the window, and read the diff.
//
// These tests sit inside the package: the window has no HTTP API, and
// teatest drives its Bubble Tea model, which Run builds and never
// exports. cmd/fh/watch_test.go runs the whole fh watch as a process.

// now is the clock of every golden file: the recorded waits began between
// 08:24 and 11:59:30 on the same day.
var now = time.Date(2026, 12, 11, 12, 0, 0, 0, time.UTC)

func recorded(t *testing.T, name string) []byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// wsMessages are the recorded /ws messages after the snapshot, in order.
func wsMessages(t *testing.T) []tea.Msg {
	t.Helper()
	var out []tea.Msg
	sc := bufio.NewScanner(bytes.NewReader(recorded(t, "ws.jsonl")))
	sc.Buffer(nil, 1<<20)
	for sc.Scan() {
		out = append(out, eventMsg(bytes.Clone(sc.Bytes())))
	}
	if err := sc.Err(); err != nil {
		t.Fatal(err)
	}
	return out
}

// runWindow runs the window in a teatest program of 80×24, sends it msgs,
// quits with q, and returns the model it ended with.
func runWindow(t *testing.T, bell func(), msgs ...tea.Msg) *model {
	t.Helper()
	m := newModel(func() time.Time { return now }, bell)
	tm := teatest.NewTestModel(t, m, teatest.WithInitialTermSize(80, 24))
	for _, msg := range msgs {
		tm.Send(msg)
	}
	tm.Type("q")
	return tm.FinalModel(t, teatest.WithFinalTimeout(10*time.Second)).(*model)
}

// requireGolden compares the window's last frame, without colours, with
// testdata/<test name>.golden.
func requireGolden(t *testing.T, m *model) {
	t.Helper()
	golden.RequireEqual(t, []byte(ansi.Strip(m.View())))
}

func connected() tea.Msg { return connMsg{state: stateConnected, port: 4815} }

func TestWindowConnected(t *testing.T) {
	m := runWindow(t, nil, connected(), eventMsg(recorded(t, "state.json")))
	requireGolden(t, m)
}

func TestWindowAfterWSEvents(t *testing.T) {
	msgs := append([]tea.Msg{connected(), eventMsg(recorded(t, "state.json"))}, wsMessages(t)...)
	requireGolden(t, runWindow(t, nil, msgs...))
}

func TestWindowNothingWaits(t *testing.T) {
	msgs := append([]tea.Msg{connected(), eventMsg(recorded(t, "state.json"))}, wsMessages(t)...)
	msgs = append(msgs, eventMsg(`{"type":"inbox","inbox":[]}`))
	requireGolden(t, runWindow(t, nil, msgs...))
}

func TestWindowConnecting(t *testing.T) {
	requireGolden(t, runWindow(t, nil))
}

// fh stopped: the window keeps the last state fh sent and says so.
func TestWindowDisconnected(t *testing.T) {
	m := runWindow(t, nil, connected(), eventMsg(recorded(t, "state.json")),
		connMsg{state: stateDisconnected, err: "fh closed the connection", at: now.Add(-12 * time.Second)})
	requireGolden(t, m)
}

func TestWindowReconnecting(t *testing.T) {
	m := runWindow(t, nil, connected(), eventMsg(recorded(t, "state.json")),
		connMsg{state: stateDisconnected, err: "fh closed the connection", at: now.Add(-40 * time.Second)},
		connMsg{state: stateReconnecting, attempt: 3, err: "no fh is running", at: now.Add(-40 * time.Second)})
	requireGolden(t, m)
}

// After the reconnect, fh's new snapshot replaces the old state.
func TestWindowReconnected(t *testing.T) {
	m := runWindow(t, nil, connected(), eventMsg(recorded(t, "state.json")),
		connMsg{state: stateDisconnected, err: "fh closed the connection", at: now.Add(-40 * time.Second)},
		connMsg{state: stateReconnecting, attempt: 2, at: now.Add(-40 * time.Second)},
		connMsg{state: stateConnected, port: 4816},
		eventMsg(`{"type":"snapshot","launch":"launch-2","projects":[{"path":"/repos/fullharness","name":"fullharness","autopilot":true}],"inbox":[],"autopilot":[],"prItems":[]}`))
	requireGolden(t, m)
}

// A narrow window cuts the summary line instead of wrapping it.
func TestWindowNarrow(t *testing.T) { sized(t, 50, 24) }

// A low window lists the oldest waits and counts the rest.
func TestWindowLow(t *testing.T) { sized(t, 80, 12) }

func sized(t *testing.T, w, h int) {
	t.Helper()
	m := newModel(func() time.Time { return now }, nil)
	tm := teatest.NewTestModel(t, m, teatest.WithInitialTermSize(w, h))
	tm.Send(connected())
	tm.Send(eventMsg(recorded(t, "state.json")))
	tm.Type("q")
	requireGolden(t, tm.FinalModel(t, teatest.WithFinalTimeout(10*time.Second)).(*model))
}
