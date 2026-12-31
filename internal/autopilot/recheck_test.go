package autopilot_test

import (
	"slices"
	"testing"

	"github.com/philipsahli/fullharness/internal/autopilot"
	"github.com/philipsahli/fullharness/internal/tracker"
)

// What the user changes while a look runs counts from the look's next
// start on. The Runner is driven with fake Deps, because each change here
// lands during the look's first start.

func TestALookChecksAgainBeforeEachStart(t *testing.T) {
	for _, c := range []struct {
		name   string
		change func(m *machine, limit *int, paused *bool)
		want   []string
	}{
		{"nothing changes", func(*machine, *int, *bool) {}, []string{"/a/a1/11", "/a/a2/11", "/a/a3/11"}},
		{"the user switches Autopilot off", func(m *machine, _ *int, _ *bool) { m.projects = nil }, []string{"/a/a1/11"}},
		{"the user lowers the turns at once", func(_ *machine, limit *int, _ *bool) { *limit = 2 }, []string{"/a/a1/11", "/a/a2/11"}},
		{"fh starts to update", func(_ *machine, _ *int, paused *bool) { *paused = true }, []string{"/a/a1/11"}},
		{"the user moves the next Feature out of Now", func(m *machine, _ *int, _ *bool) {
			m.boards["/a"] = []tracker.Feature{one("a1"), feature("a2", startable11, leftNow), one("a3")}
		}, []string{"/a/a1/11", "/a/a3/11"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			limit, paused := 4, false
			m := newMachine(t, 0, map[string][]tracker.Feature{"/a": {one("a1"), one("a2"), one("a3")}}, autopilot.Record{},
				func(d *autopilot.Deps) {
					d.TurnLimit = func(string) int { return limit }
					d.Paused = func() bool { return paused }
				})
			m.onStart = func(id string) error {
				if id == "/a/a1/11" {
					m.mu.Lock()
					defer m.mu.Unlock()
					c.change(m, &limit, &paused)
				}
				return nil
			}
			look := m.step("/a")
			m.wantStarts(c.want...)
			if len(look.Did) != len(c.want) {
				t.Errorf("did %+v, want only the starts", look.Did)
			}
		})
	}
}

// A start that panics gives its place back, so the cap isn't one turn
// lower for good.
func TestAStartThatPanicsGivesItsPlaceBack(t *testing.T) {
	m := newMachine(t, 1, map[string][]tracker.Feature{"/a": {one("a1")}, "/b": {one("b1")}}, autopilot.Record{})
	m.onStart = func(id string) error {
		if id == "/a/a1/11" {
			panic("start")
		}
		return nil
	}
	func() {
		defer func() {
			if recover() == nil {
				t.Error("the panic was swallowed, want it to reach the caller")
			}
		}()
		m.step("/a")
	}()
	m.step("/b")
	if got := m.started(); !slices.Contains(got, "/b/b1/11") {
		t.Errorf("starts %v, want b's turn: nothing runs", got)
	}
}
