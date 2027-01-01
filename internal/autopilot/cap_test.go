package autopilot_test

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/philipsahli/fullharness/internal/autopilot"
	"github.com/philipsahli/fullharness/internal/classify"
	"github.com/philipsahli/fullharness/internal/session"
	"github.com/philipsahli/fullharness/internal/tracker"
)

// At most max_turns Autopilot turns run at once across all Projects (#354,
// ADR 0020). These tests drive one Runner over several Projects with fake
// Deps, so a start can take as long as the test wants
// (CODING_STANDARDS.md, "Tests go through the API"). internal/app has the
// same rules end to end.

// machine is fh's Projects and Sessions as the runner sees them. running
// counts the turns by itself, from the moment a start is asked for until
// the test ends the turn, so it can disagree with the runner's count.
type machine struct {
	t        *testing.T
	r        *autopilot.Runner
	sessions fakeSessions

	mu       sync.Mutex
	boards   map[string][]tracker.Feature
	projects []autopilot.Project // with Autopilot on
	starts   []string            // "project/feature/ticket", as asked for
	running  int
	most     int // the highest running was
	// onStart, if set, runs in each start before its Session exists; an
	// error fails the start.
	onStart func(key string) error
}

// newMachine is a Runner with cap most over boards; every Project runs up
// to 2 turns at once, and every turn ends done.
func newMachine(t *testing.T, most int, boards map[string][]tracker.Feature, rec autopilot.Record, mod ...func(*autopilot.Deps)) *machine {
	t.Helper()
	m := &machine{t: t, boards: boards}
	for path := range boards {
		m.projects = append(m.projects, autopilot.Project{Path: path, Agent: "claude"})
	}
	slices.SortFunc(m.projects, func(a, b autopilot.Project) int { return slices.Compare([]byte(a.Path), []byte(b.Path)) })
	d := autopilot.Deps{
		Projects: func() []autopilot.Project {
			m.mu.Lock()
			defer m.mu.Unlock()
			return slices.Clone(m.projects)
		},
		TurnLimit: func(string) int { return 2 },
		MaxTurns:  most,
		Board: func(path string, _ bool) ([]tracker.Feature, bool) {
			m.mu.Lock()
			defer m.mu.Unlock()
			return m.boards[path], true
		},
		Sessions: &m.sessions,
		Start:    m.start,
		FollowUp: func(string, string, string, string) error { return nil },
		Classify: func(context.Context, classify.Input) classify.Result {
			return classify.Result{Verdict: classify.Done}
		},
		Load: func(r *autopilot.Record) error { *r = rec; return nil },
		Save: func(autopilot.Record) error { return nil },
		Log:  slog.New(slog.NewTextHandler(io.Discard, nil)),
	}
	for _, f := range mod {
		f(&d)
	}
	r, err := autopilot.New(d)
	if err != nil {
		t.Fatal(err)
	}
	m.r = r
	return m
}

func (m *machine) start(s autopilot.Start) (string, error) {
	key := s.Project + "/" + s.Link.Feature + "/" + s.Link.Ticket
	m.mu.Lock()
	m.starts = append(m.starts, key)
	m.running++
	m.most = max(m.most, m.running)
	onStart := m.onStart
	m.mu.Unlock()
	if onStart != nil {
		if err := onStart(key); err != nil {
			m.mu.Lock()
			m.running--
			m.mu.Unlock()
			return "", err
		}
	}
	m.sessions.add(session.Summary{ID: key, Project: s.Project, State: session.Working, Autopilot: true, Link: &s.Link})
	return key, nil
}

// step looks at the Project at path once.
func (m *machine) step(path string) autopilot.Look {
	return m.r.Step(autopilot.Project{Path: path, Agent: "claude"}, false)
}

// ends ends the turn in Session key.
func (m *machine) ends(key string) {
	m.mu.Lock()
	m.running--
	m.mu.Unlock()
	turnEnds(m.r, key)
}

func (m *machine) started() []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return slices.Clone(m.starts)
}

func (m *machine) wantStarts(want ...string) {
	m.t.Helper()
	if got := m.started(); !slices.Equal(got, want) {
		m.t.Fatalf("starts %v, want %v", got, want)
	}
}

// set puts Session id in state, or removes it for "".
func (f *fakeSessions) set(id, state string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.list = slices.DeleteFunc(f.list, func(s session.Summary) bool { return s.ID == id && state == "" })
	for i := range f.list {
		if f.list[i].ID == id {
			f.list[i].State = state
		}
	}
}

// startable is Features ids, each with Startable Tickets 11 and 12.
func startable(ids ...string) []tracker.Feature {
	var out []tracker.Feature
	for _, id := range ids {
		out = append(out, feature(id, startable11, another))
	}
	return out
}

func TestAFourthTurnNeverStartsUntilOneOfThreeEnds(t *testing.T) {
	// one is a Feature with one Startable Ticket.
	one := func(id string) tracker.Feature { return feature(id, startable11) }
	for _, c := range []struct {
		name string
		free func(m *machine)
	}{
		{"a turn of the other Project ends", func(m *machine) { m.ends("/a/a1/11") }},
		{"a turn of its own Project ends", func(m *machine) { m.ends("/b/b1/11") }},
		{"a Session of the other Project exits", func(m *machine) { m.exits("/a/a1/11") }},
		{"a Session of the other Project is closed", func(m *machine) {
			m.sessions.set("/a/a1/11", "")
			m.r.TurnFreed(context.Background(), "/a/a1/11")
		}},
		{"a turn ends in a Project whose Autopilot was switched off", func(m *machine) {
			m.mu.Lock()
			m.projects = m.projects[1:]
			m.mu.Unlock()
			m.ends("/a/a1/11")
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			m := newMachine(t, 3, map[string][]tracker.Feature{
				"/a": {one("a1"), one("a2")}, "/b": {one("b1"), one("b2")}}, autopilot.Record{})
			m.step("/a")
			m.step("/b")
			three := []string{"/a/a1/11", "/a/a2/11", "/b/b1/11"}
			m.wantStarts(three...)

			// b has a turn free, and its next look says what it waits for.
			look := m.step("/b")
			if len(look.Did) != 0 {
				t.Errorf("did %+v at the cap, want nothing", look.Did)
			}
			if st := look.Statuses[1]; st.Kind != autopilot.StatusIdle || st.Reason != autopilot.ReasonMachineBusy {
				t.Errorf("b2 %+v, want idle, Machine busy", st)
			}
			m.r.TurnFreed(context.Background(), "mine") // nothing is free: another Session exited
			m.wantStarts(three...)

			c.free(m)
			m.wantStarts(append(three, "/b/b2/11")...)
		})
	}
}

// The runner counts turns as the decision does: a turn of a Feature out of
// Now, or in a Project whose Autopilot is off, counts; one that waits at a
// Stop point doesn't, nor does a Session the user started.
func TestWhatCountsTowardTheCap(t *testing.T) {
	in := func(path string, s autopilot.Step) autopilot.Step { s.Project = path; return s }
	for _, c := range []struct {
		name        string
		project     string
		verdict     classify.Verdict
		state       string
		byAutopilot bool // Autopilot took a step in the Session
		counts      bool
	}{
		{"a turn in a Project with Autopilot off", "/off", "", session.Working, true, true},
		{"a turn that waits on a permission request", "/off", "", session.Waiting, true, true},
		{"a turn of a Feature out of Now", "/a", "", session.Working, true, true},
		{"a turn that ended at a question", "/off", classify.Asking, session.Waiting, true, false},
		{"a Session that exited", "/off", "", session.Exited, true, false},
		{"the user's own Session", "/off", "", session.Working, false, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			var rec autopilot.Record
			if c.byAutopilot {
				rec = record(ended(in(c.project, step("old", "11", "implement")), "s1", c.verdict))
			}
			m := newMachine(t, 1, map[string][]tracker.Feature{"/a": {feature("old", leftNow), feature("new", startable11)}}, rec)
			m.sessions.add(session.Summary{ID: "s1", Project: c.project, State: c.state})
			look := m.step("/a")
			if got := len(m.started()) == 0; got != c.counts {
				t.Errorf("starts %v, want the turn to count: %v", m.started(), c.counts)
			}
			if got := look.Statuses[1].Reason == autopilot.ReasonMachineBusy; got != c.counts {
				t.Errorf("new is %+v, want Machine busy: %v", look.Statuses[1], c.counts)
			}
		})
	}
}

// Every way to start a turn asks the cap: none of them starts here, no
// failure is recorded, and each starts once the machine is free.
func TestEveryKindOfTurnWaitsForTheCap(t *testing.T) {
	atReview := func(f *tracker.Feature) {
		f.Tickets[0].Stage, f.Tickets[0].Next = tracker.StageReview, tracker.TicketStep(tracker.StageReview)
	}
	a := func(s autopilot.Step) autopilot.Step { s.Project = "/a"; return s }
	implemented := ended(a(step("login", "11", "implement")), "old", classify.Done)
	oldSession := session.Summary{ID: "old", Project: "/a", State: session.Idle, Autopilot: true,
		Link: &tracker.Link{Feature: "login", Ticket: "11"}}
	revise := a(step("login", "", autopilot.SkillRevise))
	var sent []string
	for _, c := range []struct {
		name    string
		feature tracker.Feature
		rec     autopilot.Record
		mod     func(*autopilot.Deps)
		skill   string
	}{
		{name: "a Startable Ticket", feature: feature("login", startable11), skill: "implement"},
		{name: "a step of the whole Feature", feature: feature("login", func(f *tracker.Feature) { f.Stage, f.Tickets = tracker.StageSpec, nil }), skill: "to-tickets"},
		{name: "a revision", feature: feature("login"), rec: autopilot.Record{Revisions: []autopilot.Revision{{Step: revise, Ref: "#10"}}}, skill: autopilot.SkillRevise},
		{name: "a review as the next message", feature: feature("login", atReview), rec: record(implemented), skill: "code-review"},
		{name: "a rebase", feature: feature("login", conflicts), rec: record(ended(a(step("login", "11", "code-review")), "old", classify.Done)),
			mod: rebases(autopilot.ConflictStays, &sent), skill: autopilot.SkillConflictFix},
		{name: "a resume", feature: feature("login", func(f *tracker.Feature) { f.Tickets[0].AheadBranch = "11-form" }), mod: func(d *autopilot.Deps) {
			d.Branch = func(string, string) (autopilot.BranchState, bool) { return autopilot.BranchState{Head: "c0"}, true }
		}, skill: autopilot.ResumeSkill()},
	} {
		t.Run(c.name, func(t *testing.T) {
			// Next proposes export, once nothing in Now has a turn to start.
			board := withNow(c.feature)
			var mod []func(*autopilot.Deps)
			if c.mod != nil {
				mod = append(mod, c.mod)
			}
			m := newMachine(t, 1, map[string][]tracker.Feature{"/a": board, "/b": {feature("other", startable11)}}, c.rec, mod...)
			if len(c.rec.Actions) > 0 && c.skill == "code-review" {
				m.sessions.add(oldSession)
			}
			m.step("/b")
			// Nothing recorded: no failed start, and no Roadmap candidates,
			// since the Project has a turn to start.
			if did := m.step("/a").Did; len(did) != 0 {
				t.Fatalf("did %+v at the cap, want nothing", did)
			}
			m.ends("/b/other/11")
			h := m.r.History("/a")
			var last autopilot.Event
			for _, f := range h {
				for _, e := range f.Events {
					last = e
				}
			}
			if last.Kind != autopilot.KindSkill || last.Skill != c.skill {
				t.Errorf("the last event once a turn is free %+v, want %s to start", last, c.skill)
			}
		})
	}
}

// A Project with nothing to start records its Stop points and proposes
// Roadmap candidates while other Projects' turns reach the cap.
func TestTheCapStopsOnlyStarts(t *testing.T) {
	m := newMachine(t, 1, map[string][]tracker.Feature{"/a": withNow(feature("login", atSpecUnapproved)), "/b": startable("other")}, autopilot.Record{})
	m.step("/b")
	var got []string
	for _, e := range m.step("/a").Did {
		got = append(got, e.Reason)
	}
	if want := []string{autopilot.ReasonSpecApproval, autopilot.ReasonRoadmapCandidates}; !slices.Equal(got, want) {
		t.Errorf("recorded %v at the cap, want %v", got, want)
	}
}

func atSpecUnapproved(f *tracker.Feature) {
	f.Stage, f.Approved, f.Tickets = tracker.StageSpec, false, nil
}

// At the cap no rebase turn comes, so the Inbox shows the PR; once a turn
// is free it is about to come. A PR whose own rebase turn runs stays away
// though that turn reaches the cap.
func TestFixesConflictNextIsFalseAtTheCap(t *testing.T) {
	var sent []string
	reviewed := step("login", "11", "code-review")
	reviewed.Project = "/a"
	m := newMachine(t, 1, map[string][]tracker.Feature{"/a": {feature("login", conflicts)}, "/b": {feature("other", startable11)}},
		record(ended(reviewed, "old", classify.Done)), func(d *autopilot.Deps) {
			rebases(autopilot.ConflictStays, &sent)(d)
			fix := d.FixConflict
			d.FixConflict = func(p, f, tk string, pr int) (string, error) {
				id, err := fix(p, f, tk, pr)
				d.Sessions.(*fakeSessions).add(session.Summary{ID: id, Project: p, State: session.Working, Autopilot: true})
				return id, err
			}
		})
	m.step("/b")
	m.step("/a")
	if len(sent) != 0 || m.r.FixesConflictNext("/a", "login", "11", 5) {
		t.Errorf("rebase turns %v or FixesConflictNext true at the cap, want neither", sent)
	}
	m.ends("/b/other/11")
	if len(sent) != 1 || !m.r.FixesConflictNext("/a", "login", "11", 5) {
		t.Errorf("rebase turns %v, want one that runs, so FixesConflictNext true", sent)
	}
}

// While a start of one Project takes its time, its turn counts already and
// no lock is held: another Project looks, reads the history and is refused.
// The start fails, so the turn goes back and the other Project gets it.
func TestAStartThatTakesTimeHoldsItsTurnButNoLock(t *testing.T) {
	asked, fail := make(chan string), make(chan struct{})
	m := newMachine(t, 1, map[string][]tracker.Feature{"/a": {feature("a1", startable11)}, "/b": {feature("b1", startable11)}}, autopilot.Record{})
	m.onStart = func(key string) error {
		if key != "/a/a1/11" {
			return nil
		}
		asked <- key
		<-fail
		return errors.New("no Agent")
	}
	done := make(chan struct{})
	go func() { defer close(done); m.step("/a") }()
	<-asked

	if did := m.step("/b").Did; len(did) != 0 {
		t.Errorf("b did %+v while a's start holds the last turn, want nothing", did)
	}
	m.step("/c") // nothing there; it steps nobody
	m.r.History("")
	m.wantStarts("/a/a1/11")

	close(fail)
	<-done
	m.wantStarts("/a/a1/11", "/b/b1/11")
	if m.most != 1 {
		t.Errorf("%d turns at once, want 1", m.most)
	}
}

// Starts that always fail give their turn back to the Project that waits.
// Here each Project looks, and is refused, during the other's start, so
// each failure finds the other one waiting. A Project is looked at once
// for it; the next tick tries again.
func TestProjectsWhoseStartsFailDoNotStepEachOtherInALoop(t *testing.T) {
	m := newMachine(t, 1, map[string][]tracker.Feature{"/a": {feature("a1", startable11)}, "/b": {feature("b1", startable11)}}, autopilot.Record{})
	other := map[string]string{"/a/a1/11": "/b", "/b/b1/11": "/a"}
	m.onStart = func(key string) error {
		if len(m.started()) > 10 {
			return nil // ends the loop
		}
		m.step(other[key])
		return errors.New("no Agent")
	}
	m.step("/a")
	m.wantStarts("/a/a1/11", "/b/b1/11")
}

// Four Projects step at the same time, each with more to do than its share
// of the cap, and each start takes a moment. The turns never pass the cap,
// and nothing but the ends of turns steps a Project again after its first
// look, so a turn given to nobody would leave Tickets unstarted.
func TestProjectsThatStepAtOnceNeverPassTheCap(t *testing.T) {
	const most = 3
	boards, all := map[string][]tracker.Feature{}, 0
	for p := range 4 {
		boards[fmt.Sprintf("/p%d", p)] = startable("f1", "f2", "f3")
		all += 3 * 2 // Features, Tickets of each
	}
	// ticks: every Project also looks again and again, as on many ticks.
	for _, ticks := range []bool{false, true} {
		t.Run(fmt.Sprintf("ticks=%v", ticks), func(t *testing.T) {
			m := newMachine(t, most, boards, autopilot.Record{}, func(d *autopilot.Deps) {
				d.Sessions = slowList{d.Sessions.(*fakeSessions)}
			})
			startedTurns := make(chan string, all)
			m.onStart = func(key string) error {
				time.Sleep(5 * time.Millisecond) //nolint:forbidigo // a slow start, not a wait
				startedTurns <- key
				return nil
			}
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			var wg sync.WaitGroup
			for p := range boards {
				wg.Go(func() {
					for m.step(p); ticks && ctx.Err() == nil; {
						m.step(p)
					}
				})
			}
			for range all {
				select {
				case key := <-startedTurns:
					wg.Go(func() {
						m.waitRecorded(key)
						m.ends(key)
					})
				case <-time.After(30 * time.Second):
					t.Fatalf("%d of %d Tickets started, then nothing more: %v", len(m.started()), all, m.started())
				}
			}
			cancel()
			wg.Wait()
			if m.most > most {
				t.Errorf("%d turns ran at once, want at most %d", m.most, most)
			}
			if got := m.started(); len(got) != all {
				t.Errorf("%d starts %v, want each of the %d Tickets once", len(got), got, all)
			}
		})
	}
}

// slowList returns a list that is a moment old, so a start of another
// Project gets the time to be recorded between the list and the count.
type slowList struct{ *fakeSessions }

func (s slowList) List() []session.Summary {
	defer time.Sleep(200 * time.Microsecond) //nolint:forbidigo // a slow fake, not a wait
	return s.fakeSessions.List()
}

// waitRecorded waits until the runner has recorded the turn in Session
// key: a real turn doesn't end before its start returned.
func (m *machine) waitRecorded(key string) {
	project := key[:3]
	for deadline := time.Now().Add(30 * time.Second); time.Now().Before(deadline); time.Sleep(100 * time.Microsecond) { //nolint:forbidigo // polls inside a deadline loop
		if slices.ContainsFunc(m.r.Actions(project), func(a autopilot.Action) bool { return a.Session == key }) {
			return
		}
	}
	m.t.Errorf("the turn in %s was never recorded", key)
}
