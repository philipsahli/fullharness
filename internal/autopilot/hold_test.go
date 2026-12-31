package autopilot_test

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/philipsahli/fullharness/internal/autopilot"
	"github.com/philipsahli/fullharness/internal/classify"
	"github.com/philipsahli/fullharness/internal/session"
	"github.com/philipsahli/fullharness/internal/tracker"
)

// A Stop point holds only its Feature (#351, ADR 0020): the runner skips a
// Feature whose turn waits for the user and goes on with the others.

var pilot = autopilot.Project{Path: proj, Agent: "claude"}

// another adds Startable Ticket 12, so only a hold keeps the Feature from
// a new turn.
func another(f *tracker.Feature) {
	f.Tickets = append(f.Tickets, tracker.Ticket{Number: "12", Ref: "#12", Stage: tracker.StageTickets, Startable: true,
		Next: tracker.TicketStep(tracker.StageTickets)})
}

// verdictOf answers every turn end with v.
func verdictOf(v classify.Verdict) func(*autopilot.Deps) {
	return func(d *autopilot.Deps) {
		d.Classify = func(context.Context, classify.Input) classify.Result { return classify.Result{Verdict: v} }
	}
}

// record is the Record of these turns, oldest first.
func record(turns ...func() (autopilot.Action, []autopilot.Event)) autopilot.Record {
	s := snap(nil, nil, turns...)
	return autopilot.Record{Actions: s.Actions, History: s.History}
}

// wantStarted checks which steps l started.
func wantStarted(t *testing.T, l autopilot.Look, want ...autopilot.Step) {
	t.Helper()
	var got []autopilot.Step
	for _, e := range l.Did {
		if e.Kind == autopilot.KindSkill {
			got = append(got, e.Step)
		}
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("the look started %+v, want %+v", got, want)
	}
}

func turnEnds(r *autopilot.Runner, id string) {
	r.TurnEnded(context.Background(), session.TurnEnd{Session: id, StopReason: "end_turn"}, t0.Add(time.Minute))
}

// Every verdict steps the Project at once: here nothing else looks at it,
// and search starts.
func TestATurnThatEndsStepsTheProjectAtOnceWhateverItsVerdict(t *testing.T) {
	for _, v := range []classify.Verdict{classify.Asking, classify.Stuck, classify.Unsure, classify.Done, classify.Changes} {
		t.Run(string(v), func(t *testing.T) {
			board := []tracker.Feature{feature("login"), feature("search", startable11)}
			r, starts := runner(t, board, []session.Summary{sess("s1", session.Waiting)},
				record(ended(step("login", "11", "implement"), "s1", "")), verdictOf(v))

			turnEnds(r, "s1")

			if len(*starts) != 1 || (*starts)[0].Link.Feature != "search" {
				t.Errorf("starts %+v, want search's Ticket", *starts)
			}
		})
	}
}

func TestAStopPointHoldsOnlyItsFeature(t *testing.T) {
	login, search, audit := step("login", "11", "implement"), step("search", "11", "implement"), step("audit", "11", "implement")
	board := []tracker.Feature{feature("login", another), feature("search", startable11), feature("audit", startable11)}
	r, starts := runner(t, board, []session.Summary{sess("s1", session.Waiting)}, record(ended(login, "s1", classify.Asking)),
		verdictOf(classify.Asking))

	// Login's question holds login, though its Ticket 12 is Startable.
	wantStarted(t, r.Step(pilot, false), search)
	// Search's turn runs and takes the one turn slot.
	wantStarted(t, r.Step(pilot, false))
	// Search asks too: both are held, and audit starts.
	turnEnds(r, "started-1")
	if len(*starts) != 2 || (*starts)[1].Link.Feature != "audit" {
		t.Fatalf("starts %+v, want search, then audit", *starts)
	}
	look := r.Step(pilot, false)
	wantStarted(t, look)
	want := []autopilot.Turn{
		{Step: audit, Session: "started-2", Running: true},
		{Step: search, Session: "started-1", Reason: autopilot.ReasonAsking},
		{Step: login, Session: "s1", Reason: autopilot.ReasonAsking},
	}
	if !reflect.DeepEqual(look.FeatureTurns, want) {
		t.Errorf("turns of the Features %+v, want %+v", look.FeatureTurns, want)
	}
}

// The user's answer ends the turn in login's Session done: login goes on.
func TestAHeldFeatureGoesOnOnceTheUserAnswered(t *testing.T) {
	board := []tracker.Feature{feature("login", another)}
	r, starts := runner(t, board, []session.Summary{sess("s1", session.Waiting)},
		record(ended(step("login", "11", "implement"), "s1", classify.Asking)), verdictOf(classify.Done))

	wantStarted(t, r.Step(pilot, false))
	turnEnds(r, "s1")
	if len(*starts) != 1 || (*starts)[0].Link.Ticket != "12" {
		t.Errorf("starts %+v, want login's Ticket 12 after the answer", *starts)
	}
}

// A step of the whole Feature waits too: login's to-tickets Session exited
// mid-turn, so its retro would start in a new Session (#362) but for the
// hold. Search goes on.
func TestAHeldFeaturesNextWholeFeatureStepWaits(t *testing.T) {
	login := feature("login", ticket11Closed)
	login.Closed, login.Stage = true, tracker.StageShipped
	r, _ := runner(t, []tracker.Feature{login, feature("search", startable11)}, []session.Summary{sess("s1", session.Exited)},
		record(ended(step("login", "", "to-tickets"), "s1", "")))
	wantStarted(t, r.Step(pilot, false), step("search", "11", "implement"))
}

// An older turn that still runs takes the turn slot, though a newer turn
// of another Feature ended done: two turns never run at a limit of 1.
func TestAnOlderRunningTurnTakesTheTurnSlot(t *testing.T) {
	board := []tracker.Feature{feature("login"), feature("search"), feature("audit", startable11)}
	r, _ := runner(t, board, []session.Summary{sess("s1", session.Working), sess("s2", session.Idle)},
		record(ended(step("login", "11", "implement"), "s1", ""), ended(step("search", "11", "implement"), "s2", classify.Done)))
	wantStarted(t, r.Step(pilot, false))
}

// Each Session that exited mid-turn gets its Stop point in the history,
// not only the Project's latest.
func TestEveryExitedTurnIsRecordedAsAStopPoint(t *testing.T) {
	login, search := step("login", "11", "implement"), step("search", "11", "implement")
	r, _ := runner(t, []tracker.Feature{feature("login"), feature("search")},
		[]session.Summary{sess("s1", session.Exited), sess("s2", session.Exited)}, record(ended(login, "s1", ""), ended(search, "s2", "")))
	want := []autopilot.Event{
		{Step: search, Kind: autopilot.KindStop, Session: "s2", Reason: autopilot.ReasonExited},
		{Step: login, Kind: autopilot.KindStop, Session: "s1", Reason: autopilot.ReasonExited},
	}
	if got := did(r.Step(pilot, false)); !reflect.DeepEqual(got, want) {
		t.Errorf("did %+v, want %+v", got, want)
	}
	if got := did(r.Step(pilot, false)); len(got) != 0 {
		t.Errorf("the next look did %+v, want nothing", got)
	}
}

func TestARevisionWaitsOnlyForItsOwnFeature(t *testing.T) {
	board := []tracker.Feature{feature("login"), feature("search")}
	rec := record(ended(step("login", "11", "implement"), "s1", classify.Asking))
	revise := func(id string) autopilot.Revision {
		return autopilot.Revision{Step: step(id, "", autopilot.SkillRevise), Ref: "#" + id, Note: "Shorter"}
	}
	// Login's is older, but login waits at its question.
	rec.Revisions = []autopilot.Revision{revise("login"), revise("search")}
	r, starts := runner(t, board, []session.Summary{sess("s1", session.Waiting)}, rec)

	wantStarted(t, r.Step(pilot, false), step("search", "", autopilot.SkillRevise))
	if len(*starts) != 1 || (*starts)[0].Note != "Shorter" {
		t.Errorf("starts %+v, want search's revision with the note", *starts)
	}
}

// No turn slot is taken here, so only login's own question keeps its
// revision waiting; the user's answer lets it start.
func TestARevisionOfAHeldFeatureWaitsForTheAnswer(t *testing.T) {
	rec := record(ended(step("login", "11", "implement"), "s1", classify.Asking))
	rec.Revisions = []autopilot.Revision{{Step: step("login", "", autopilot.SkillRevise), Ref: "#login"}}
	r, starts := runner(t, []tracker.Feature{feature("login")}, []session.Summary{sess("s1", session.Waiting)}, rec, verdictOf(classify.Done))

	wantStarted(t, r.Step(pilot, false))
	turnEnds(r, "s1")
	if len(*starts) != 1 || (*starts)[0].Skill != autopilot.SkillRevise {
		t.Errorf("starts %+v, want login's revision after the answer", *starts)
	}
}

func TestARevisionThatFailsToStartDoesNotKeepAnotherFeaturesWaiting(t *testing.T) {
	var rec autopilot.Record
	for _, id := range []string{"login", "search"} {
		rec.Revisions = append(rec.Revisions, autopilot.Revision{Step: step(id, "", autopilot.SkillRevise), Ref: "#" + id})
	}
	r, _ := runner(t, []tracker.Feature{feature("login"), feature("search")}, nil, rec, func(d *autopilot.Deps) {
		start := d.Start
		d.Start = func(s autopilot.Start) (string, error) {
			if s.Link.Feature == "login" {
				return "", errors.New("no Worktree")
			}
			return start(s)
		}
	})
	wantStarted(t, r.Step(pilot, false), step("search", "", autopilot.SkillRevise))
}

// On the local tracker a revision runs in the main tree. It waits, with no
// failed start, while another Feature's Autopilot turn runs there; next to
// the user's own Session it fails to start (#422).
func TestARevisionWaitsForTheTurnInTheMainTree(t *testing.T) {
	atSpec := func(f *tracker.Feature) { f.Stage, f.Approved, f.Tickets = tracker.StageSpec, false, nil }
	for _, c := range []struct {
		name string
		rec  autopilot.Record
		want bool // the start is tried
	}{
		{"another Feature's turn runs there", record(ended(step("login", "", "to-tickets"), "s1", "")), false},
		{"the user's own Session is there", autopilot.Record{}, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			n := 2
			s1 := sess("s1", session.Working)
			s1.Worktree = proj
			c.rec.Revisions = []autopilot.Revision{{Step: step("search", "", autopilot.SkillRevise), Ref: "#search"}}
			tried := false
			r, _ := runner(t, []tracker.Feature{feature("login"), feature("search", atSpec)}, []session.Summary{s1}, c.rec, atOnce(&n),
				func(d *autopilot.Deps) {
					d.FeatureWorktree = func(string, string) string { return proj }
					d.Start = func(autopilot.Start) (string, error) { tried = true; return "", session.ErrWorktreeUse }
				})
			r.Step(pilot, false)
			if tried != c.want {
				t.Errorf("the revision's start was tried: %v, want %v", tried, c.want)
			}
		})
	}
}

// WaitsForUser names every Feature that waits, also while another
// Feature's turn runs, so each gets its Inbox item.
func TestWaitsForUserNamesEveryFeatureThatWaits(t *testing.T) {
	board := []tracker.Feature{feature("login"), feature("search"), feature("audit")}
	r, _ := runner(t, board, []session.Summary{sess("s1", session.Waiting), sess("s2", session.Exited), sess("s3", session.Working)},
		record(ended(step("login", "11", "implement"), "s1", classify.Asking), ended(step("search", "11", "implement"), "s2", ""),
			ended(step("audit", "11", "implement"), "s3", "")))
	got := r.WaitsForUser(proj, func() ([]tracker.Feature, bool) { return board, true })
	if want := map[string]bool{"login": true, "search": true}; !reflect.DeepEqual(got, want) {
		t.Errorf("WaitsForUser %v, want %v", got, want)
	}
}

// A Stop point keeps the Roadmap candidates away (GLOSSARY.md: no turn
// runs or waits), though it takes no turn slot.
func TestNoRoadmapCandidatesWhileAFeatureWaitsAtAStopPoint(t *testing.T) {
	r, _ := runner(t, candidatesBoard(), []session.Summary{sess("s1", session.Waiting)},
		record(ended(step("login", "11", "implement"), "s1", classify.Asking)))
	if look := r.Step(pilot, false); look.Candidates != nil || len(look.Did) != 0 {
		t.Errorf("candidates %+v, did %+v; want none while login waits", look.Candidates, look.Did)
	}
}

// conflicts puts Ticket 11 at Review with PR 5 in conflict with main.
func conflicts(f *tracker.Feature) {
	f.Tickets[0].Stage = tracker.StageReview
	f.Tickets[0].PRs = []tracker.PRRecord{{Number: 5, State: tracker.PROpen, Merge: tracker.MergeDirty}}
}

// A rebase turn waits for its own Feature's Stop point and for a free turn
// slot, not for another Feature's Stop point. While it can't start, the
// Inbox shows the PR (FixesConflictNext, #296).
func TestARebaseTurnWaitsOnlyForItsOwnFeature(t *testing.T) {
	for _, c := range []struct {
		name    string
		other   autopilot.Step
		verdict classify.Verdict // "" while the other turn runs
		state   string
		fixes   bool
	}{
		{"another Feature waits", step("login", "11", "implement"), classify.Asking, session.Waiting, true},
		{"the Feature's other Ticket waits", step("search", "12", "implement"), classify.Asking, session.Waiting, false},
		{"another Feature's turn runs", step("login", "11", "implement"), "", session.Working, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			board := []tracker.Feature{feature("login"), feature("search", conflicts)}
			sent := 0
			r, _ := runner(t, board, []session.Summary{sess("s1", session.Idle), sess("s2", c.state)},
				record(ended(step("search", "11", "code-review"), "s1", classify.Done), ended(c.other, "s2", c.verdict)),
				func(d *autopilot.Deps) {
					d.Conflict = func(string, string, string, int) (autopilot.ConflictState, error) {
						return autopilot.ConflictStays, nil
					}
					d.FixConflict = func(string, string, string, int) (string, error) { sent++; return "s1", nil }
				})
			r.Step(pilot, false)
			if got := sent == 1; got != c.fixes {
				t.Errorf("%d rebase turns sent, want one: %v", sent, c.fixes)
			}
			if got := r.FixesConflictNext(proj, "search", "11", 5); got != c.fixes {
				t.Errorf("FixesConflictNext %v, want %v", got, c.fixes)
			}
		})
	}
}
