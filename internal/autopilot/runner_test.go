package autopilot_test

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"reflect"
	"slices"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/philipsahli/fullharness/internal/autopilot"
	apstatus "github.com/philipsahli/fullharness/internal/autopilot/status"
	"github.com/philipsahli/fullharness/internal/classify"
	"github.com/philipsahli/fullharness/internal/session"
	"github.com/philipsahli/fullharness/internal/tracker"
)

// Runner.Step returns its Look (#682), which no HTTP route shows, so these
// tests drive the runner with fake Deps: a fixed board in place of gh and
// a Start that records the Session in place of an Agent
// (CODING_STANDARDS.md, "Tests go through the API", names this exception).

// fakeSessions is fh's Sessions as the runner reads them.
type fakeSessions struct {
	mu   sync.Mutex
	list []session.Summary
}

func (f *fakeSessions) List() []session.Summary {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.list)
}

func (f *fakeSessions) Get(id string) (session.Detail, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, s := range f.list {
		if s.ID == id {
			return session.Detail{Summary: s}, nil
		}
	}
	return session.Detail{}, errors.New("no Session " + id)
}

func (f *fakeSessions) add(s session.Summary) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.list = append(f.list, s)
}

// runner is a Runner on board with rec loaded; each Start opens a Working
// Session "started-N" and is kept in starts. mod changes its Deps.
func runner(t *testing.T, board []tracker.Feature, sessions []session.Summary, rec autopilot.Record, mod ...func(*autopilot.Deps)) (*autopilot.Runner, *[]autopilot.Start) {
	t.Helper()
	ss := &fakeSessions{list: sessions}
	var starts []autopilot.Start
	d := autopilot.Deps{
		Projects: func() []autopilot.Project { return []autopilot.Project{{Path: proj, Agent: "claude"}} },
		Board: func(string, bool) ([]tracker.Feature, bool) {
			return board, board != nil
		},
		Sessions: ss,
		Start: func(s autopilot.Start) (string, error) {
			starts = append(starts, s)
			id := "started-" + strconv.Itoa(len(starts))
			ss.add(session.Summary{ID: id, Project: proj, State: session.Working, Autopilot: true,
				Link: &tracker.Link{Feature: s.Link.Feature, Ticket: s.Link.Ticket}})
			return id, nil
		},
		FollowUp: func(string, string, string, string) error { return nil },
		Classify: func(context.Context, classify.Input) classify.Result { return classify.Result{} },
		Load:     func(r *autopilot.Record) error { *r = rec; return nil },
		Save:     func(autopilot.Record) error { return nil },
		Log:      slog.New(slog.NewTextHandler(io.Discard, nil)),
	}
	for _, m := range mod {
		m(&d)
	}
	r, err := autopilot.New(d)
	if err != nil {
		t.Fatal(err)
	}
	return r, &starts
}

// startable11 makes Ticket 11 Startable at Tickets, as the board derives it.
func startable11(f *tracker.Feature) {
	f.Tickets[0].Stage, f.Tickets[0].Startable, f.Tickets[0].Ref = tracker.StageTickets, true, "#11"
	f.Tickets[0].Next = tracker.TicketStep(tracker.StageTickets)
}

// did is what a Look did, without the times.
func did(l autopilot.Look) []autopilot.Event {
	out := []autopilot.Event{}
	for _, e := range l.Did {
		e.Time = time.Time{}
		out = append(out, e)
	}
	return out
}

func TestStepReturnsTheLook(t *testing.T) {
	board := []tracker.Feature{feature("login", startable11)}
	r, starts := runner(t, board, nil, autopilot.Record{})

	look := r.Step(autopilot.Project{Path: proj, Agent: "claude"}, false)

	// The Autopilot statuses it decided on, before it acted: nothing held
	// the Project, so it started Ticket 11.
	if want := []autopilot.Status{idle("login", nothingToStart)}; !reflect.DeepEqual(look.Statuses, want) {
		t.Errorf("statuses\n%+v\nwant\n%+v", look.Statuses, want)
	}
	if look.Turns != nil {
		t.Errorf("turns %+v, want none: nothing held the Project when it looked", look.Turns)
	}
	want := []autopilot.Event{{Step: step("login", "11", "implement"), Kind: autopilot.KindSkill, Session: "started-1"}}
	if got := did(look); !reflect.DeepEqual(got, want) {
		t.Errorf("did %+v, want %+v", got, want)
	}
	if len(*starts) != 1 {
		t.Errorf("%d starts, want 1", len(*starts))
	}

	// The next look finds the turn running in the one turn slot, and does
	// nothing.
	look = r.Step(autopilot.Project{Path: proj, Agent: "claude"}, false)
	if want := []autopilot.Turn{{Step: step("login", "11", "implement"), Session: "started-1", Running: true}}; !reflect.DeepEqual(look.Turns, want) {
		t.Errorf("turns %+v, want %+v", look.Turns, want)
	}
	if len(look.Did) != 0 {
		t.Errorf("did %+v, want nothing while the turn runs", look.Did)
	}
}

// The runner's hold, WaitsForUser (which the Inbox's Resume item reads,
// #564) and the Autopilot status read one decision (ADR 0030), so they
// agree in each case of its table.
func TestTheHoldWaitsForUserAndTheStatusAgree(t *testing.T) {
	implement11 := step("login", "11", "implement")
	search := func(f *tracker.Feature) {
		f.Tickets[0].Number = "21"
		startable11(f)
		f.Tickets[0].Ref = "#21"
	}
	searchStarts := autopilot.Event{Step: step("search", "21", "implement"), Kind: autopilot.KindSkill, Session: "started-1"}
	for _, c := range []struct {
		name    string
		state   string           // the turn's Session
		verdict classify.Verdict // "" while it runs, or when its Session exited
		login   func(*tracker.Feature)
		// waits: WaitsForUser names login, and login's status is waiting;
		// holds: the look starts nothing for search, which is busy with
		// login. A Stop point holds login only (#351).
		waits, holds bool
		did          []autopilot.Event
	}{
		{name: "the holder", state: session.Waiting, verdict: classify.Asking, waits: true, did: []autopilot.Event{searchStarts}},
		{name: "an exited Session", state: session.Exited, waits: true,
			did: []autopilot.Event{{Step: implement11, Kind: autopilot.KindStop, Session: "s1", Reason: autopilot.ReasonExited}, searchStarts}},
		{name: "a closed Ticket", state: session.Waiting, verdict: classify.Asking, login: ticket11Closed,
			did: []autopilot.Event{searchStarts}},
		{name: "a running turn", state: session.Working, holds: true},
	} {
		t.Run(c.name, func(t *testing.T) {
			login := feature("login")
			if c.login != nil {
				c.login(&login)
			}
			board := []tracker.Feature{login, feature("search", search)}
			a, h := turn(implement11, "s1", c.verdict)
			rec := autopilot.Record{Actions: []autopilot.Action{a}, History: h}
			sessions := []session.Summary{sess("s1", c.state)}
			r, _ := runner(t, board, sessions, rec)

			// The Autopilot status, as fh works it out on a fresh read.
			statuses := apstatus.Of(apstatus.Input{Project: proj, On: true, Features: board, Actions: rec.Actions,
				History: rec.History, Sessions: sessions, TurnLimit: autopilot.TurnLimit})
			waiting := r.WaitsForUser(proj, func() ([]tracker.Feature, bool) { return board, true })
			waits := waiting["login"]
			if waiting["search"] {
				t.Error("WaitsForUser names search, want only login")
			}
			look := r.Step(autopilot.Project{Path: proj, Agent: "claude"}, false)

			if !reflect.DeepEqual(look.Statuses, statuses) {
				t.Errorf("the look decided\n%+v\nthe status says\n%+v", look.Statuses, statuses)
			}
			loginWaits := statuses[0].Kind == apstatus.Waiting
			if waits != c.waits || loginWaits != c.waits {
				t.Errorf("WaitsForUser %v, login %s; want both to say waits=%v", waits, statuses[0].Kind, c.waits)
			}
			busy := statuses[1].Reason == apstatus.ProjectBusy
			held := !slices.ContainsFunc(look.Did, func(e autopilot.Event) bool { return e.Kind == autopilot.KindSkill })
			if held != c.holds || busy != c.holds {
				t.Errorf("the look held the Project: %v, search is %s/%s; want both to say holds=%v",
					held, statuses[1].Kind, statuses[1].Reason, c.holds)
			}
			want := c.did
			if want == nil {
				want = []autopilot.Event{}
			}
			if got := did(look); !reflect.DeepEqual(got, want) {
				t.Errorf("did %+v, want %+v", got, want)
			}
		})
	}
}

// A turn the user started in a Ticket's Session ends, and the classifier
// hasn't answered yet: until it does, the Ticket isn't at rest, so a look
// neither updates its PR nor records a Stop point for it on the verdict
// of the turn before (#654). TurnEnding marks the turn end at once, as fh
// does when the turn ends; TurnEnded records the verdict later.
func TestATurnEndWithoutItsVerdictKeepsTheTicketBusy(t *testing.T) {
	behind := func(f *tracker.Feature) {
		f.Tickets[0].Stage = tracker.StageReview
		f.Tickets[0].PRs = []tracker.PRRecord{{Number: 5, State: tracker.PROpen, Checks: tracker.ChecksPassed, Merge: tracker.MergeBehind}}
	}
	board := []tracker.Feature{feature("login", behind)}
	review := step("login", "11", "code-review")
	a, h := turn(review, "s1", classify.Done)
	// The user's turn in s1 has ended: the Session is idle again.
	ss := &fakeSessions{list: []session.Summary{sess("s1", session.Idle)}}
	var updates []int
	r, err := autopilot.New(autopilot.Deps{
		Projects:     func() []autopilot.Project { return []autopilot.Project{{Path: proj, Agent: "claude"}} },
		Board:        func(string, bool) ([]tracker.Feature, bool) { return board, true },
		Sessions:     ss,
		Start:        func(autopilot.Start) (string, error) { return "", errors.New("no start in this test") },
		FollowUp:     func(string, string, string, string) error { return nil },
		ScreenReview: func(string, tracker.Ticket) (bool, bool) { return false, true },
		UpdateBranch: func(_, _, _ string, pr int) (bool, error) { updates = append(updates, pr); return true, nil },
		Classify: func(context.Context, classify.Input) classify.Result {
			return classify.Result{Verdict: classify.Done}
		},
		Load: func(r *autopilot.Record) error {
			*r = autopilot.Record{Actions: []autopilot.Action{a}, History: h}
			return nil
		},
		Save: func(autopilot.Record) error { return nil },
		Log:  slog.New(slog.NewTextHandler(io.Discard, nil)),
	})
	if err != nil {
		t.Fatal(err)
	}
	p := autopilot.Project{Path: proj, Agent: "claude"}

	r.TurnEnding("s1")
	if look := r.Step(p, false); len(look.Did) != 0 || len(updates) != 0 {
		t.Fatalf("a look before the verdict did %+v and updated PRs %v, want nothing", look.Did, updates)
	}

	// A done verdict looks at the Project at once.
	r.TurnEnded(context.Background(), session.TurnEnd{Session: "s1", StopReason: "end_turn"}, t0.Add(time.Minute))
	if !slices.Equal(updates, []int{5}) {
		t.Errorf("updated PRs %v after the verdict, want [5]", updates)
	}
}

// endingSessions is fakeSessions whose first Get runs end first: a turn
// that ends while a look reads the Session.
type endingSessions struct {
	*fakeSessions
	end func()
}

func (e *endingSessions) Get(id string) (session.Detail, error) {
	if end := e.end; end != nil {
		e.end = nil
		end()
	}
	return e.fakeSessions.Get(id)
}

// fh marks a turn as ending (TurnEnding) while its Session still shows
// Working, then shows it idle. A look that reads the mark before that and
// the Session after it would see neither and act on the verdict of the
// turn before (#654 review). So the look reads the Session first.
func TestATurnThatEndsWhileALookReadsItKeepsTheTicketBusy(t *testing.T) {
	behind := func(f *tracker.Feature) {
		f.Tickets[0].Stage = tracker.StageReview
		f.Tickets[0].PRs = []tracker.PRRecord{{Number: 5, State: tracker.PROpen, Checks: tracker.ChecksPassed, Merge: tracker.MergeBehind}}
	}
	board := []tracker.Feature{feature("login", behind)}
	a, h := turn(step("login", "11", "code-review"), "s1", classify.Done)
	// The user's turn in s1 runs.
	fake := &fakeSessions{list: []session.Summary{sess("s1", session.Working)}}
	ss := &endingSessions{fakeSessions: fake}
	var updates []int
	r, err := autopilot.New(autopilot.Deps{
		Projects:     func() []autopilot.Project { return []autopilot.Project{{Path: proj, Agent: "claude"}} },
		Board:        func(string, bool) ([]tracker.Feature, bool) { return board, true },
		Sessions:     ss,
		Start:        func(autopilot.Start) (string, error) { return "", errors.New("no start in this test") },
		FollowUp:     func(string, string, string, string) error { return nil },
		ScreenReview: func(string, tracker.Ticket) (bool, bool) { return false, true },
		UpdateBranch: func(_, _, _ string, pr int) (bool, error) { updates = append(updates, pr); return true, nil },
		Classify: func(context.Context, classify.Input) classify.Result {
			return classify.Result{Verdict: classify.Done}
		},
		Load: func(r *autopilot.Record) error {
			*r = autopilot.Record{Actions: []autopilot.Action{a}, History: h}
			return nil
		},
		Save: func(autopilot.Record) error { return nil },
		Log:  slog.New(slog.NewTextHandler(io.Discard, nil)),
	})
	if err != nil {
		t.Fatal(err)
	}
	// The turn ends as the look first reads s1, in fh's order.
	ss.end = func() {
		r.TurnEnding("s1")
		fake.mu.Lock()
		fake.list[0].State = session.Idle
		fake.mu.Unlock()
	}
	if look := r.Step(autopilot.Project{Path: proj, Agent: "claude"}, false); len(look.Did) != 0 || len(updates) != 0 {
		t.Fatalf("a look as the turn ended did %+v and updated PRs %v, want nothing", look.Did, updates)
	}
}

// An implement turn ends done and its Ticket goes to Review: nothing in Now
// is Startable, but the runner is about to start the review. The save of
// the verdict kicks the status goroutine before that look, so a decision
// made from the record then must not show Roadmap candidates, though the
// same list was recorded before the turn (#702 review).
func TestRoadmapCandidatesDontShowBetweenTwoTurnsOfATicket(t *testing.T) {
	atReview := func(f *tracker.Feature) {
		f.Tickets[0].Stage, f.Tickets[0].Ref = tracker.StageReview, "#11"
		f.Tickets[0].Next = tracker.TicketStep(tracker.StageReview)
	}
	board := withNow(feature("login", atReview))
	implement := step("login", "11", "implement")
	a, h := turn(implement, "s1", "")
	before := recorded("next1", "next0", "approved2")
	before.Time = t0.Add(-time.Hour)
	ss := &fakeSessions{list: []session.Summary{sess("s1", session.Idle)}}
	var saves []autopilot.Decision
	r, err := autopilot.New(autopilot.Deps{
		Projects: func() []autopilot.Project { return []autopilot.Project{{Path: proj, Agent: "claude"}} },
		Board:    func(string, bool) ([]tracker.Feature, bool) { return board, true },
		Sessions: ss,
		Start:    func(autopilot.Start) (string, error) { return "", errors.New("no start in this test") },
		FollowUp: func(string, string, string, string) error { return nil },
		Classify: func(context.Context, classify.Input) classify.Result {
			return classify.Result{Verdict: classify.Done}
		},
		Load: func(r *autopilot.Record) error {
			*r = autopilot.Record{Actions: []autopilot.Action{a}, History: append([]autopilot.Event{before}, h...)}
			return nil
		},
		// What the status goroutine, kicked by this save, would decide.
		Save: func(rec autopilot.Record) error {
			saves = append(saves, autopilot.Decide(autopilot.Snapshot{Project: proj, On: true, Board: board,
				Actions: rec.Actions, History: rec.History, Sessions: ss.List(), TurnLimit: 1, Now: time.Now().UTC()}))
			return nil
		},
		Log: slog.New(slog.NewTextHandler(io.Discard, nil)),
	})
	if err != nil {
		t.Fatal(err)
	}

	r.TurnEnded(context.Background(), session.TurnEnd{Session: "s1", StopReason: "end_turn"}, t0.Add(time.Minute))

	if len(saves) == 0 {
		t.Fatal("the verdict was never saved")
	}
	for _, st := range saves[0].Statuses {
		if st.OfProject() {
			t.Errorf("the decision at the verdict's save shows %+v, want no Roadmap candidates before the review starts", st)
		}
	}
	// The list is the one recorded before the turn: only a new list is
	// recorded (#701).
	if saves[0].RecordCandidates {
		t.Errorf("the decision at the verdict's save records %+v again, want the unchanged list not recorded", saves[0].Candidates)
	}
}

// Roadmap candidates (#702): a look that finds nothing Startable in Now
// records the list once, as a Stop point of the Project that takes no turn
// slot. A Ticket that becomes Startable starts at the next look, and the
// Stop point is gone from the decision then.
func TestALookRecordsRoadmapCandidatesOnceAndDoesNotHoldTheProject(t *testing.T) {
	board := candidatesBoard()
	r, starts := runner(t, board, nil, autopilot.Record{})
	p := autopilot.Project{Path: proj, Agent: "claude"}

	look := r.Step(p, false)

	want := []autopilot.Event{{Step: autopilot.Step{Project: proj}, Kind: autopilot.KindStop,
		Reason: autopilot.ReasonRoadmapCandidates, Candidates: []string{"next1", "next0", "approved2"}}}
	if got := did(look); !reflect.DeepEqual(got, want) {
		t.Errorf("did %+v, want %+v", got, want)
	}
	if look.Turns != nil {
		t.Errorf("turns %+v, want none: Roadmap candidates take no turn slot", look.Turns)
	}
	if waits := r.WaitsForUser(proj, func() ([]tracker.Feature, bool) { return board, true }); len(waits) != 0 {
		t.Errorf("WaitsForUser %v, want none: Roadmap candidates hold no Feature", waits)
	}

	again := r.Step(p, false)
	if len(again.Did) != 0 {
		t.Errorf("the next look did %+v, want nothing: the same list is recorded once", again.Did)
	}
	// The look decides before it records, so the recorded list shows from
	// the next look on.
	if got := again.Statuses[len(again.Statuses)-1]; !reflect.DeepEqual(got, threeCandidates()) {
		t.Errorf("the Project's last status %+v, want %+v", got, threeCandidates())
	}

	startable11(&board[0])
	started := r.Step(p, false)

	wantStart := []autopilot.Event{{Step: step("login", "11", "implement"), Kind: autopilot.KindSkill, Session: "started-1"}}
	if got := did(started); !reflect.DeepEqual(got, wantStart) {
		t.Errorf("did %+v, want the start of Ticket 11 %+v", got, wantStart)
	}
	if len(*starts) != 1 || started.Candidates != nil {
		t.Errorf("starts %+v, candidates %+v; want Ticket 11 started and no candidates", *starts, started.Candidates)
	}
}
