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
	// said is each Session's last Agent message, which Get returns as its
	// transcript.
	said map[string]string
}

// say ends Session id's turn with the Agent message text: the Session is
// idle again.
func (f *fakeSessions) say(id, text string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.said == nil {
		f.said = map[string]string{}
	}
	f.said[id] = text
	for i := range f.list {
		if f.list[i].ID == id {
			f.list[i].State = session.Idle
		}
	}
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
			d := session.Detail{Summary: s}
			if text, ok := f.said[id]; ok {
				d.Transcript = []session.Item{{Type: "agent", Text: text}}
			}
			return d, nil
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
// Session "started-N" and is kept in starts.
func runner(t *testing.T, board []tracker.Feature, sessions []session.Summary, rec autopilot.Record) (*autopilot.Runner, *[]autopilot.Start) {
	t.Helper()
	r, starts, _ := runnerWith(t, board, sessions, rec, nil)
	return r, starts
}

// runnerWith is runner with its Deps changed by mod (nil: none), and its
// fake Sessions.
func runnerWith(t *testing.T, board []tracker.Feature, sessions []session.Summary, rec autopilot.Record, mod func(*autopilot.Deps)) (*autopilot.Runner, *[]autopilot.Start, *fakeSessions) {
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
	if mod != nil {
		mod(&d)
	}
	r, err := autopilot.New(d)
	if err != nil {
		t.Fatal(err)
	}
	return r, &starts, ss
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

	// The next look finds the turn running: it holds the Project, and the
	// look does nothing.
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
	for _, c := range []struct {
		name    string
		state   string           // the turn's Session
		verdict classify.Verdict // "" while it runs, or when its Session exited
		login   func(*tracker.Feature)
		// waits: WaitsForUser, and login's status is waiting; holds: the
		// look starts nothing for search, which is busy with login.
		waits, holds bool
		did          []autopilot.Event
	}{
		{name: "the holder", state: session.Waiting, verdict: classify.Asking, waits: true, holds: true},
		{name: "an exited Session", state: session.Exited, waits: true, holds: true,
			did: []autopilot.Event{{Step: implement11, Kind: autopilot.KindStop, Session: "s1", Reason: autopilot.ReasonExited}}},
		{name: "a closed Ticket", state: session.Waiting, verdict: classify.Asking, login: ticket11Closed,
			did: []autopilot.Event{{Step: step("search", "21", "implement"), Kind: autopilot.KindSkill, Session: "started-1"}}},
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
			waits := r.WaitsForUser(proj, func() ([]tracker.Feature, bool) { return board, true })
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

// The triage turn (#703): a look with nothing to build starts /triage on
// the oldest Untriaged issue. Its turn end records the Triage proposal of
// the Project from the turn's last message, which takes no turn slot and
// keeps the next look from starting another triage turn. A message with
// no valid block still records the Stop point, with the raw text and the
// parse error.
func TestATriageTurnStartsWhenIdleAndItsEndRecordsTheTriageProposal(t *testing.T) {
	block := "I read #1. It belongs under the Autopilot Spec.\n\n```fh-triage\n" +
		"labels: ready-for-agent, enhancement\nparent: #701\ncomment:\nFits #701.\nSecond line.\n```"
	for _, c := range []struct {
		name, said string
		want       autopilot.TriageProposal
	}{
		{name: "a proposal block", said: block, want: autopilot.TriageProposal{
			Labels: []string{"ready-for-agent", "enhancement"}, Parent: "#701", Comment: "Fits #701.\nSecond line."}},
		{name: "no block", said: "I couldn't decide.", want: autopilot.TriageProposal{
			Raw: "I couldn't decide.", Error: "no fh-triage block"}},
		{name: "a block with no labels", said: "```fh-triage\nparent: none\ncomment:\nHm.\n```", want: autopilot.TriageProposal{
			Raw: "```fh-triage\nparent: none\ncomment:\nHm.\n```", Error: "the block names no labels"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			board := []tracker.Feature{feature("login")}
			r, starts, ss := runnerWith(t, board, nil, autopilot.Record{}, func(d *autopilot.Deps) {
				d.Untriaged = func(string) []tracker.Untriaged { return untriaged() }
				d.Classify = func(context.Context, classify.Input) classify.Result {
					return classify.Result{Verdict: classify.Done}
				}
			})
			p := autopilot.Project{Path: proj, Agent: "claude"}

			look := r.Step(p, false)

			wantDid := []autopilot.Event{{Step: triageStep("1"), Kind: autopilot.KindSkill, Session: "started-1"}}
			if got := did(look); !reflect.DeepEqual(got, wantDid) {
				t.Fatalf("did %+v, want the triage turn on #1 %+v", got, wantDid)
			}
			if want := []autopilot.Start{{Project: proj, Agent: "claude", Skill: autopilot.SkillTriage, Ref: "#1"}}; !reflect.DeepEqual(*starts, want) {
				t.Errorf("starts %+v, want %+v", *starts, want)
			}

			ss.say("started-1", c.said)
			r.TurnEnded(context.Background(), session.TurnEnd{Session: "started-1", StopReason: "end_turn"}, time.Now())

			after := r.Step(p, false)
			if len(after.Did) != 0 || after.Turns != nil {
				t.Errorf("the look after the turn end did %+v with turns %+v, want nothing: the proposal is open and holds nothing", after.Did, after.Turns)
			}
			want := autopilot.Status{Project: proj, Kind: autopilot.StatusWaiting, Reason: autopilot.ReasonTriageProposal,
				Skill: autopilot.SkillTriage, Ticket: "1", Session: "started-1", Triage: &c.want}
			if got := after.Statuses[len(after.Statuses)-1]; !reflect.DeepEqual(got, want) {
				t.Errorf("the Project's last status\n%+v %+v\nwant\n%+v %+v", got, got.Triage, want, want.Triage)
			}
			if r.WaitsForUser(proj, func() ([]tracker.Feature, bool) { return board, true }) {
				t.Error("WaitsForUser, want not: a Triage proposal doesn't hold the Project")
			}
		})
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
	if got := look.Statuses[len(look.Statuses)-1]; !reflect.DeepEqual(got, threeCandidates()) {
		t.Errorf("the Project's last status %+v, want %+v", got, threeCandidates())
	}
	if r.WaitsForUser(proj, func() ([]tracker.Feature, bool) { return board, true }) {
		t.Error("WaitsForUser, want not: Roadmap candidates don't hold the Project")
	}

	if again := r.Step(p, false); len(again.Did) != 0 {
		t.Errorf("the next look did %+v, want nothing: the same list is recorded once", again.Did)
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
