package autopilot_test

import (
	"reflect"
	"slices"
	"strconv"
	"testing"

	"github.com/philipsahli/fullharness/internal/autopilot"
	"github.com/philipsahli/fullharness/internal/classify"
	"github.com/philipsahli/fullharness/internal/session"
	"github.com/philipsahli/fullharness/internal/tracker"
)

// Up to N turns per Project, one per Feature (#352, ADR 0020): one look
// fills every free turn slot, across revisions, next steps and rebase
// turns. internal/app has the same rules end to end; here are the mixes
// that are hard to set up there.

// atOnce sets the Project's turns at once; the test may change *n later.
func atOnce(n *int) func(*autopilot.Deps) {
	return func(d *autopilot.Deps) { d.TurnLimit = func(string) int { return *n } }
}

func TestOneLookFillsEveryFreeTurnSlotOneTurnPerFeature(t *testing.T) {
	first := func(id string) autopilot.Step { return step(id, "11", "implement") }
	// Login has two Startable Tickets, 11 and 12.
	board := []tracker.Feature{feature("login", startable11, another), feature("search", startable11), feature("audit", startable11)}
	for n, want := range map[int][]autopilot.Step{
		1: {first("login")},
		2: {first("login"), first("search")},
		4: {first("login"), first("search"), first("audit")},
	} {
		t.Run(strconv.Itoa(n), func(t *testing.T) {
			r, _ := runner(t, board, nil, autopilot.Record{}, atOnce(&n))
			wantStarted(t, r.Step(pilot, false), want...)
			wantStarted(t, r.Step(pilot, false))
		})
	}
}

func TestATurnThatRunsLeavesTheOtherSlotsFree(t *testing.T) {
	n := 2
	board := []tracker.Feature{feature("login", another), feature("search", startable11), feature("audit", startable11)}
	r, _ := runner(t, board, []session.Summary{sess("s1", session.Working)}, record(ended(step("login", "11", "implement"), "s1", "")), atOnce(&n))
	wantStarted(t, r.Step(pilot, false), step("search", "11", "implement"))
}

func TestLoweringTheTurnsStartsNothingUntilFewerRun(t *testing.T) {
	n := 2
	board := []tracker.Feature{feature("login", startable11), feature("search", startable11), feature("audit", startable11)}
	r, starts := runner(t, board, nil, autopilot.Record{}, atOnce(&n), verdictOf(classify.Asking))
	r.Step(pilot, false)

	n = 1
	if look := r.Step(pilot, false); len(look.Turns) != 2 || len(look.Did) != 0 {
		t.Errorf("turns %+v, did %+v; want both turns running and nothing done", look.Turns, look.Did)
	}
	turnEnds(r, "started-1")
	if len(*starts) != 2 {
		t.Fatalf("starts %+v while one turn runs at a setting of 1, want the first two", *starts)
	}
	turnEnds(r, "started-2")
	if len(*starts) != 3 || (*starts)[2].Link.Feature != "audit" {
		t.Errorf("starts %+v, want audit once no turn runs", *starts)
	}
}

// rebases answers every Conflict with state and records the PRs it sent a
// rebase turn for, each in a Session of its own.
func rebases(state autopilot.ConflictState, sent *[]string) func(*autopilot.Deps) {
	return func(d *autopilot.Deps) {
		d.Conflict = func(string, string, string, int) (autopilot.ConflictState, error) { return state, nil }
		d.FixConflict = func(_, feature, ticket string, pr int) (string, error) {
			*sent = append(*sent, feature+"/"+ticket)
			return "fix-" + feature, nil
		}
	}
}

// conflictsToo adds Ticket 12 at Review with PR 6 in conflict with main.
func conflictsToo(f *tracker.Feature) {
	f.Tickets = append(f.Tickets, tracker.Ticket{Number: "12", Stage: tracker.StageReview,
		PRs: []tracker.PRRecord{{Number: 6, State: tracker.PROpen, Merge: tracker.MergeDirty}}})
}

// All three ways to start a turn in one look: a revision, a next step and
// a rebase. Each Feature also has work for another of them, which waits.
func TestOneLookMixesRevisionsNextStepsAndRebasesOnePerFeature(t *testing.T) {
	board := []tracker.Feature{
		feature("login", conflicts, another),           // rebase, but its Ticket 12 comes first
		feature("search", startable11),                 // next step, but its revision comes first
		feature("audit", conflicts, conflictsToo),      // two rebases: one at a time
		feature("export", conflicts), feature("notes"), // one more rebase, and nothing to do
	}
	done := func(id, ticket string) func() (autopilot.Action, []autopilot.Event) {
		return ended(step(id, ticket, "code-review"), "old-"+id+ticket, classify.Done)
	}
	revise := step("search", "", autopilot.SkillRevise)
	next := step("login", "12", "implement")
	rebase := func(id string) autopilot.Step {
		s := step(id, "11", autopilot.SkillConflictFix)
		s.Round = 1
		return s
	}
	for n, want := range map[int][]autopilot.Step{
		1: {revise},
		2: {revise, next},
		3: {revise, next, rebase("audit")},
		4: {revise, next, rebase("audit"), rebase("export")},
	} {
		t.Run(strconv.Itoa(n), func(t *testing.T) {
			rec := record(done("login", "11"), done("audit", "11"), done("audit", "12"), done("export", "11"))
			rec.Revisions = []autopilot.Revision{{Step: revise, Ref: "#search"}}
			var sent []string
			r, _ := runner(t, board, nil, rec, atOnce(&n), rebases(autopilot.ConflictStays, &sent))
			wantStarted(t, r.Step(pilot, false), want...)
			if wantSent := []string{"audit/11", "export/11"}[:max(n-2, 0)]; !slices.Equal(sent, wantSent) {
				t.Errorf("rebase turns %v, want %v", sent, wantSent)
			}
		})
	}
}

// Roadmap candidates are recorded only by a look that starts nothing: here
// the look sends a rebase turn and has a free slot left.
func TestAPartlyFilledLookRecordsNoRoadmapCandidates(t *testing.T) {
	n := 2
	for _, c := range []struct {
		name  string
		state autopilot.ConflictState
		want  []autopilot.EventKind
	}{
		{"a rebase turn starts", autopilot.ConflictStays, []autopilot.EventKind{autopilot.KindSkill}},
		{"nothing starts", autopilot.ConflictSkip, []autopilot.EventKind{autopilot.KindStop}},
	} {
		t.Run(c.name, func(t *testing.T) {
			var sent []string
			r, _ := runner(t, withNow(feature("login", conflicts)), nil, record(ended(step("login", "11", "code-review"), "old", classify.Done)),
				atOnce(&n), rebases(c.state, &sent))
			var got []autopilot.EventKind
			for _, e := range r.Step(pilot, false).Did {
				got = append(got, e.Kind)
			}
			if !reflect.DeepEqual(got, c.want) {
				t.Errorf("did %v, want %v", got, c.want)
			}
		})
	}
}

// Search's PR conflicts, but fh can't tell yet, so its rebase turn waits
// for a later look. The turn this look started for login counts: with it
// every slot is taken at 1, so the Inbox shows the PR; at 2 one is free.
func TestFixesConflictNextCountsTheTurnsTheLookStarted(t *testing.T) {
	for n, want := range map[int]bool{1: false, 2: true} {
		t.Run(strconv.Itoa(n), func(t *testing.T) {
			var sent []string
			r, _ := runner(t, []tracker.Feature{feature("login", startable11), feature("search", conflicts)}, nil,
				record(ended(step("search", "11", "code-review"), "old", classify.Done)), atOnce(&n), rebases(autopilot.ConflictSkip, &sent))
			wantStarted(t, r.Step(pilot, false), step("login", "11", "implement"))
			if got := r.FixesConflictNext(proj, "search", "11", 5); got != want {
				t.Errorf("FixesConflictNext %v, want %v", got, want)
			}
		})
	}
}

// The look starts login's Ticket 12; login's PR of Ticket 11 waits for that
// turn, though a slot is free, so the Inbox shows it.
func TestFixesConflictNextIsFalseOnceTheLookStartedTheFeature(t *testing.T) {
	n := 2
	var sent []string
	r, _ := runner(t, []tracker.Feature{feature("login", conflicts, another)}, nil,
		record(ended(step("login", "11", "code-review"), "old", classify.Done)), atOnce(&n), rebases(autopilot.ConflictStays, &sent))
	wantStarted(t, r.Step(pilot, false), step("login", "12", "implement"))
	if len(sent) != 0 || r.FixesConflictNext(proj, "login", "11", 5) {
		t.Errorf("rebase turns %v, FixesConflictNext true or a rebase sent; want neither while login's turn runs", sent)
	}
}
