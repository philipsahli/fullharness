package app_test

import (
	"net/http"
	"testing"
	"time"

	"github.com/philipsahli/fullharness/internal/autopilot"
)

// The Autopilot tests assert on a Look (GLOSSARY.md), not on the Autopilot
// status GET /api/state serves (#683). That status is the last round of
// the status goroutine, which can be from before the look a test waits
// for (#592, #654). A Look is what one look decided and did, and the call
// returns once the look is over. A look runs as long as it takes, under
// no wait budget: only the waits for what happens outside a look have one,
// such as a turn's end and its verdict, gh, or the UI.

// look runs one Autopilot look at project, past the board cache, and
// returns it.
func (f *fh) look(project string) autopilot.Look {
	f.t.Helper()
	l, ok := f.inst.Look(project)
	if !ok {
		f.t.Fatalf("no look at %s: Autopilot is off there", project)
	}
	return l
}

// maxLooks bounds settle. Each look that does something moves Autopilot
// one step on; the tests here need at most two, such as a Stop point and
// an Update branch.
const maxLooks = 5

// settle runs looks at project until one does nothing, and returns that
// one. Its decision is where Autopilot stands until something happens
// outside a look: a turn ends, the user acts, gh answers differently.
func (f *fh) settle(project string) autopilot.Look {
	f.t.Helper()
	var did [][]autopilot.Event
	for range maxLooks {
		l := f.look(project)
		if len(l.Did) == 0 {
			return l
		}
		did = append(did, l.Did)
	}
	f.t.Fatalf("%d looks at %s each did something: %v", maxLooks, project, did)
	return autopilot.Look{}
}

// idleLooks runs n looks at project and checks that each does nothing.
func (f *fh) idleLooks(project string, n int) {
	f.t.Helper()
	for range n {
		if l := f.look(project); len(l.Did) > 0 {
			f.t.Errorf("a look at %s did %+v, want nothing", project, l.Did)
		}
	}
}

// lookStatus is Feature id's Autopilot status in l's decision.
func lookStatus(t *testing.T, l autopilot.Look, id string) autopilot.Status {
	t.Helper()
	for _, s := range l.Statuses {
		if s.Feature == id {
			return s
		}
	}
	t.Fatalf("no Feature %s in the look's statuses %+v", id, l.Statuses)
	return autopilot.Status{}
}

// waitsAt checks that, once Autopilot has nothing left to do, Feature id
// of project waits at the Stop point reason, and returns its status.
func (f *fh) waitsAt(project, id string, reason autopilot.Reason) autopilot.Status {
	f.t.Helper()
	st := lookStatus(f.t, f.settle(project), id)
	if st.Kind != autopilot.StatusWaiting || st.Reason != reason {
		f.t.Fatalf("Feature %s's Autopilot status %+v, want waiting at %s", id, st, reason)
	}
	return st
}

// runningSession settles project and returns the Session of its running
// Autopilot turn, as GET /api/state lists it: the one a look started,
// whose turn the test holds on a gate.
func (f *fh) runningSession(c *http.Client, project string) map[string]any {
	f.t.Helper()
	l := f.settle(project)
	for _, turn := range l.Turns {
		if turn.Running {
			return f.autopilotSession(c, turn.Session)
		}
	}
	f.t.Fatalf("no Autopilot turn runs in %s: turns %+v, statuses %+v", project, l.Turns, l.Statuses)
	return nil
}

// unheld settles project and checks that its last look had a free turn
// slot and no held Feature, so it went on to the PRs of each: the look a
// test for "never updates" or "never rebases" needs, or it would pass for
// nothing.
func (f *fh) unheld(project string) autopilot.Look {
	f.t.Helper()
	l := f.settle(project)
	if len(l.FeatureTurns) > 0 {
		f.t.Fatalf("the look at %s was held by %+v", project, l.FeatureTurns)
	}
	return l
}

// autopilotSession is Autopilot Session id as GET /api/state lists it.
func (f *fh) autopilotSession(c *http.Client, id string) map[string]any {
	f.t.Helper()
	for _, s := range f.autopilotSessions(c) {
		if s["id"] == id {
			return s
		}
	}
	f.t.Fatalf("no Autopilot Session %s in %v", id, f.autopilotSessions(c))
	return nil
}

// waitVerdict waits until Feature id's history has its n-th classified
// turn end of skill: the verdict Autopilot records when a turn ends,
// outside a look. As in waitEvents, the budget is for each next event.
func (f *fh) waitVerdict(c *http.Client, project, id, skill string, n int) {
	f.t.Helper()
	deadline := time.Now().Add(waitBudget)
	var events []map[string]any
	for seen := 0; time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) { //nolint:forbidigo // polls inside a deadline loop
		events = historyOf(f.t, f.autopilotFeatures(c, project), id)
		got := 0
		for _, e := range events {
			if e["kind"] == "classified" && e["skill"] == skill {
				got++
			}
		}
		if got >= n {
			return
		}
		if len(events) > seen {
			seen, deadline = len(events), time.Now().Add(waitBudget)
		}
	}
	f.t.Fatalf("Feature %s never had %d verdicts on %s: %v\nclassifier calls:\n%s", id, n, skill, events, f.classifierCalls())
}
