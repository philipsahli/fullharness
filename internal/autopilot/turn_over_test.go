package autopilot_test

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/philipsahli/fullharness/internal/autopilot"
	"github.com/philipsahli/fullharness/internal/classify"
	"github.com/philipsahli/fullharness/internal/session"
	"github.com/philipsahli/fullharness/internal/tracker"
)

// A turn can be over without a verdict (its Session exited or was closed),
// or before the start that made it has returned. These tests drive the
// Runner with fake Deps, because the order of a start, an exit and a turn
// end is what they set (CODING_STANDARDS.md, "Tests go through the API").
// internal/app has the reopen and the close end to end.

// exits is what fh does when the Agent of Session id exits.
func (m *machine) exits(id string) {
	m.sessions.set(id, session.Exited)
	m.r.TurnFreed(context.Background(), id)
}

func one(id string) tracker.Feature { return feature(id, startable11) }

// Three turns are cut by an exit and their Sessions reopened: each sits
// Idle with no verdict. They take no turn slot and no place under the cap,
// but each still holds its Feature until a turn ends there.
func TestAReopenedSessionTakesNoSlotAndHoldsItsFeature(t *testing.T) {
	for _, restarted := range []bool{false, true} {
		name := "in the same fh"
		if restarted {
			name = "after a restart of fh"
		}
		t.Run(name, func(t *testing.T) {
			both := func(id string) tracker.Feature { return feature(id, startable11, another) }
			boards := map[string][]tracker.Feature{"/a": {both("a1"), both("a2")}, "/b": {both("b1")}, "/c": {one("c1"), one("c2"), one("c3")}}
			cut := []string{"/a/a1/11", "/a/a2/11", "/b/b1/11"}
			var m *machine
			if restarted {
				// fh stopped with the turns running: their Sessions come back
				// Exited, and no exit is told to the new Runner.
				var rec autopilot.Record
				for _, id := range cut {
					s := step(id[3:5], "11", "implement")
					s.Project = id[:2]
					a, h := turn(s, id, "")
					rec.Actions, rec.History = append(rec.Actions, a), append(rec.History, h...)
				}
				m = newMachine(t, 3, boards, rec, func(d *autopilot.Deps) {
					for _, id := range cut {
						d.Sessions.(*fakeSessions).add(session.Summary{ID: id, Project: id[:2], State: session.Exited, Autopilot: true})
					}
				})
			} else {
				m = newMachine(t, 3, boards, autopilot.Record{})
				m.step("/a")
				m.step("/b")
				m.wantStarts(cut...)
				for _, id := range cut {
					m.exits(id)
				}
			}
			for _, id := range cut {
				m.sessions.set(id, session.Starting) // Reopen
				m.sessions.set(id, session.Idle)
			}

			look := m.step("/a")
			if len(look.Turns) != 0 || len(look.FeatureTurns) != 2 {
				t.Errorf("turns %+v, of the Features %+v; want none that runs, and both Features held", look.Turns, look.FeatureTurns)
			}
			for _, st := range look.Statuses {
				if st.Kind != autopilot.StatusWaiting || st.Reason != autopilot.ReasonExited {
					t.Errorf("status %+v, want waiting, Session exited", st)
				}
			}
			before := len(m.started())
			m.step("/c")
			if got := m.started()[before:]; !slices.Equal(got, []string{"/c/c1/11", "/c/c2/11"}) {
				t.Errorf("c started %v, want its two turns", got)
			}

			// The user's prompt there runs and ends: a1 goes on with Ticket 12.
			m.sessions.set(cut[0], session.Working)
			if look := m.step("/a"); len(look.Did) != 0 {
				t.Errorf("did %+v while the user's turn runs in a1's Session, want nothing", look.Did)
			}
			turnEnds(m.r, cut[0])
			if got := m.started(); got[len(got)-1] != "/a/a1/12" {
				t.Errorf("starts %v, want a1's Ticket 12 last", got)
			}
		})
	}
}

// Between a turn's end and its verdict the Session is Idle with no verdict
// too. That turn still counts and shows as running, and its Feature gets
// no second turn.
func TestATurnWhoseVerdictIsPendingStillRuns(t *testing.T) {
	m := newMachine(t, 3, map[string][]tracker.Feature{"/a": {feature("a1", startable11, another)}}, autopilot.Record{})
	m.step("/a")
	m.r.TurnEnding("/a/a1/11")
	m.sessions.set("/a/a1/11", session.Idle)
	look := m.step("/a")
	if len(look.Turns) != 1 || look.Statuses[0].Kind != autopilot.StatusRunning || len(look.Did) != 0 {
		t.Errorf("turns %+v, status %+v, did %+v; want the turn running and nothing done", look.Turns, look.Statuses[0], look.Did)
	}
	// The Agent exits before the verdict: the turn did end, so this is no
	// "Session exited" in the history.
	m.exits("/a/a1/11")
	for _, h := range m.r.History("/a") {
		for _, e := range h.Events {
			if e.Reason == autopilot.ReasonExited {
				t.Errorf("history has %+v, want no exit: the turn ended", e)
			}
		}
	}
}

// A turn cut by an exit or by the user's close frees its place in its own
// Project at once, also when only the Project's own setting held the next
// Feature back.
func TestATurnCutInItsOwnProjectStepsItAtOnce(t *testing.T) {
	for _, c := range []struct {
		name string
		cut  func(m *machine, id string)
		want []string
	}{
		// The exit holds a1; its close hands a1 back.
		{"the Session exits", (*machine).exits, []string{"/a/a2/11"}},
		{"the user closes it", func(m *machine, id string) {
			m.sessions.set(id, "")
			m.r.TurnFreed(context.Background(), id)
		}, []string{"/a/a1/12"}},
		{"it exits, then the user closes it", func(m *machine, id string) {
			m.exits(id)
			m.sessions.set("/a/a2/11", session.Working)
			m.ends("/a/a2/11") // a2 has nothing more, and a1 is held
			m.sessions.set(id, "")
			m.r.TurnFreed(context.Background(), id)
		}, []string{"/a/a2/11", "/a/a1/12"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			m := newMachine(t, 0, map[string][]tracker.Feature{"/a": {feature("a1", startable11, another), one("a2")}}, autopilot.Record{},
				func(d *autopilot.Deps) { d.TurnLimit = func(string) int { return 1 } })
			m.step("/a")
			c.cut(m, "/a/a1/11")
			m.wantStarts(append([]string{"/a/a1/11"}, c.want...)...)
		})
	}
}

// Once fh shuts down, an exit steps nothing.
func TestAnExitWhileFhShutsDownStepsNothing(t *testing.T) {
	m := newMachine(t, 1, map[string][]tracker.Feature{"/a": {one("a1"), one("a2")}, "/b": {one("b1")}}, autopilot.Record{})
	m.step("/a")
	m.step("/b") // waits for the cap
	m.sessions.set("/a/a1/11", session.Exited)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	m.r.TurnFreed(ctx, "/a/a1/11")
	m.wantStarts("/a/a1/11")
}

// Every start's Session exits at once. Each exit steps its Project, which
// ends once each Feature is held: no Feature starts twice.
func TestSessionsThatExitAtOnceStartEachFeatureOnce(t *testing.T) {
	m := newMachine(t, 3, map[string][]tracker.Feature{"/a": startable("a1", "a2", "a3", "a4")}, autopilot.Record{},
		func(d *autopilot.Deps) { d.TurnLimit = func(string) int { return 1 } })
	m.step("/a")
	for i := 0; i < len(m.started()) && i < 10; i++ {
		m.exits(m.started()[i])
	}
	m.wantStarts("/a/a1/11", "/a/a2/11", "/a/a3/11", "/a/a4/11")
}

// overEarly runs over, which tells the Runner that the turn the running
// start made is over, and gives it the time to lose what it was told: it
// returns once the Runner went on to step Projects, or after a moment when
// it waits for the start, as it should. A pass never depends on the time.
func overEarly(projects <-chan struct{}, over func()) (done chan struct{}) {
	for len(projects) > 0 {
		<-projects
	}
	done = make(chan struct{})
	go func() { defer close(done); over() }()
	select {
	case <-projects:
	case <-time.After(50 * time.Millisecond):
	}
	return done
}

// tellsProjects sends on the returned channel each time the Runner reads
// the Projects, as it does to step them.
func tellsProjects() (<-chan struct{}, func(*autopilot.Deps)) {
	read := make(chan struct{}, 100)
	return read, func(d *autopilot.Deps) {
		projects := d.Projects
		d.Projects = func() []autopilot.Project {
			select {
			case read <- struct{}{}:
			default:
			}
			return projects()
		}
	}
}

// A turn can end before its start returned and is recorded. Its verdict is
// kept, for a new Session and for the next message in one that has an
// Action of an earlier step.
func TestATurnThatEndsBeforeItIsRecordedKeepsItsVerdict(t *testing.T) {
	atReview := func(f *tracker.Feature) {
		f.Tickets[0].Stage, f.Tickets[0].Ref = tracker.StageReview, "#11"
		f.Tickets[0].Next = tracker.TicketStep(tracker.StageReview)
	}
	old := sess("s1", session.Idle)
	old.Link = &tracker.Link{Feature: "login", Ticket: "11"}
	for _, c := range []struct {
		name     string
		board    tracker.Feature
		sessions []session.Summary
		rec      autopilot.Record
		id       string
		want     autopilot.Step
	}{
		{"a new Session", one("login"), nil, autopilot.Record{}, "started-1", step("login", "11", "implement")},
		{"the next message", feature("login", atReview), []session.Summary{old},
			record(ended(step("login", "11", "implement"), "s1", classify.Done)), "s1", step("login", "11", "code-review")},
	} {
		t.Run(c.name, func(t *testing.T) {
			read, tell := tellsProjects()
			var r *autopilot.Runner
			var over chan struct{}
			r, _ = runner(t, []tracker.Feature{c.board}, c.sessions, c.rec, verdictOf(classify.Asking), tell, func(d *autopilot.Deps) {
				start := d.Start
				d.Start = func(s autopilot.Start) (string, error) {
					id, err := start(s)
					over = overEarly(read, func() { turnEnds(r, id) })
					return id, err
				}
				d.FollowUp = func(id, _, _, _ string) error {
					over = overEarly(read, func() { turnEnds(r, id) })
					return nil
				}
			})
			r.Step(pilot, false)
			<-over

			want := []autopilot.Turn{{Step: c.want, Session: c.id, Reason: autopilot.ReasonAsking}}
			if got := r.Step(pilot, false).FeatureTurns; !slices.Equal(got, want) {
				t.Errorf("turns of the Features %+v, want %+v", got, want)
			}
		})
	}
}

// The same for a Session that exited before its start returned, and was
// reopened since.
func TestASessionThatExitsBeforeItsTurnIsRecordedIsMarked(t *testing.T) {
	read, tell := tellsProjects()
	m := newMachine(t, 1, map[string][]tracker.Feature{"/a": {one("a1")}}, autopilot.Record{}, tell)
	var over chan struct{}
	start := autopilot.Start{Project: "/a", Link: tracker.Link{Feature: "a1", Ticket: "11"}}
	m.onStart = func(id string) error {
		m.sessions.add(session.Summary{ID: id, Project: start.Project, State: session.Exited, Autopilot: true, Link: &start.Link})
		over = overEarly(read, func() { m.r.TurnFreed(context.Background(), id) })
		return nil
	}
	m.step("/a")
	<-over
	m.sessions.set("/a/a1/11", session.Idle)
	if look := m.step("/a"); len(look.Turns) != 0 || len(look.FeatureTurns) != 1 {
		t.Errorf("turns %+v, of the Features %+v; want a1 held by a turn that doesn't run", look.Turns, look.FeatureTurns)
	}
}
