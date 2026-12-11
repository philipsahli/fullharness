package watch

import (
	"sync/atomic"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
)

// rings runs the window on msgs and counts the bells.
func rings(t *testing.T, msgs ...tea.Msg) int64 {
	t.Helper()
	var n atomic.Int64
	runWindow(t, func() { n.Add(1) }, msgs...)
	return n.Load()
}

// The waits listed when the window opens are no news: no bell.
func TestBellSilentForWaitsAtOpen(t *testing.T) {
	if n := rings(t, connected(), eventMsg(recorded(t, "state.json"))); n != 0 {
		t.Fatalf("bell rang %d times at open, want 0", n)
	}
}

// ws.jsonl adds one permission request (r2) and ends two waits: one bell.
func TestBellRingsOncePerNewWait(t *testing.T) {
	msgs := append([]tea.Msg{connected(), eventMsg(recorded(t, "state.json"))}, wsMessages(t)...)
	// The same inbox again changes nothing: still one.
	msgs = append(msgs, msgs[3])
	if n := rings(t, msgs...); n != 1 {
		t.Fatalf("bell rang %d times, want 1", n)
	}
}

func TestBellRingsForEachOfTwoNewWaits(t *testing.T) {
	two := eventMsg(`{"type":"inbox","inbox":[
		{"type":"permission","id":"r8","session":"s8","project":"/repos/fullharness","title":"a","createdAt":"2026-12-11T11:59:00Z"},
		{"type":"permission","id":"r9","session":"s9","project":"/repos/fullharness","title":"b","createdAt":"2026-12-11T11:59:00Z"}]}`)
	if n := rings(t, connected(), eventMsg(recorded(t, "state.json")), two); n != 2 {
		t.Fatalf("bell rang %d times, want 2", n)
	}
}

// A wait that ended and came back is new again; one that lasted across a
// reconnect is not.
func TestBellAcrossReconnect(t *testing.T) {
	state := eventMsg(recorded(t, "state.json"))
	empty := eventMsg(`{"type":"snapshot","launch":"launch-2","projects":[{"path":"/repos/fullharness","name":"fullharness","autopilot":true}],"inbox":[],"autopilot":[],"prItems":[]}`)
	n := rings(t, connected(), state,
		connMsg{state: stateDisconnected}, connMsg{state: stateReconnecting, attempt: 1}, connected(), state, // same waits: no bell
		empty, state) // all three waits come back: three bells
	if n != 3 {
		t.Fatalf("bell rang %d times, want 3", n)
	}
}
