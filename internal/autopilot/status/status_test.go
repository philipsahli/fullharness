package status_test

import (
	"reflect"
	"testing"
	"time"

	"github.com/philipsahli/fullharness/internal/autopilot"
	"github.com/philipsahli/fullharness/internal/autopilot/status"
	"github.com/philipsahli/fullharness/internal/classify"
	"github.com/philipsahli/fullharness/internal/session"
	"github.com/philipsahli/fullharness/internal/tracker"
)

// The Autopilot status (GLOSSARY.md, ADR-0013): one per Feature, worked out
// from the Autopilot history, the Issue tracker and the Sessions. This is a
// package of pure logic, so its tests call it directly
// (CODING_STANDARDS.md, "Tests go through the API").

const proj = "/repo"

var (
	t0 = time.Date(2026, 11, 26, 10, 0, 0, 0, time.UTC)
	t1 = t0.Add(time.Minute)
	t2 = t0.Add(2 * time.Minute)
)

func feature(id string, mod ...func(*tracker.Feature)) tracker.Feature {
	f := tracker.Feature{ID: id, Stage: tracker.StageImplementing, Roadmap: tracker.RoadmapNow, Approved: true,
		Tickets: []tracker.Ticket{{Number: "11", Stage: tracker.StageImplementing}}}
	for _, m := range mod {
		m(&f)
	}
	return f
}

func inGroup(g string) func(*tracker.Feature) { return func(f *tracker.Feature) { f.Roadmap = g } }

func atSpec(approved bool) func(*tracker.Feature) {
	return func(f *tracker.Feature) { f.Stage, f.Approved, f.Tickets = tracker.StageSpec, approved, nil }
}

func shipped(f *tracker.Feature) {
	f.Closed, f.Stage = true, tracker.StageShipped
	f.Tickets[0].Closed, f.Tickets[0].Stage = true, tracker.StageShipped
}

func atReview(f *tracker.Feature) { f.Tickets[0].Stage = tracker.StageReview }

func sess(id, state string) session.Summary {
	return session.Summary{ID: id, Project: proj, State: state, Autopilot: true}
}

func skill(feature, ticket, name, id string, at time.Time) autopilot.Event {
	return autopilot.Event{Step: autopilot.Step{Project: proj, Feature: feature, Ticket: ticket, Skill: name},
		Kind: autopilot.KindSkill, Time: at, Session: id}
}

func classified(e autopilot.Event, v classify.Verdict, at time.Time) autopilot.Event {
	e.Kind, e.Verdict, e.Time = autopilot.KindClassified, v, at
	return e
}

func stop(e autopilot.Event, reason string, at time.Time) autopilot.Event {
	e.Kind, e.Reason, e.Time = autopilot.KindStop, reason, at
	return e
}

func failed(feature, ticket, name, msg string, at time.Time) autopilot.Event {
	return autopilot.Event{Step: autopilot.Step{Project: proj, Feature: feature, Ticket: ticket, Skill: name},
		Kind: autopilot.KindFailed, Time: at, Error: msg}
}

// statusOf runs status.Of and returns Feature id's Autopilot status.
func statusOf(t *testing.T, id string, in status.Input) status.Status {
	t.Helper()
	in.Project = proj
	for _, s := range status.Of(in) {
		if s.Feature == id {
			return s
		}
	}
	t.Fatalf("no Autopilot status for Feature %s", id)
	return status.Status{}
}

func want(kind status.Kind, mod ...func(*status.Status)) status.Status {
	s := status.Status{Project: proj, Feature: "login", Kind: kind}
	for _, m := range mod {
		m(&s)
	}
	return s
}

// idle is login's idle Autopilot status with these idle reasons, in
// order; the first is the one the badge shows.
func idle(reasons ...status.Why) status.Status {
	return want(status.Idle, func(s *status.Status) {
		s.Reason, s.Why, s.Reasons = reasons[0].Reason, reasons[0], reasons
	})
}

var nothingToStart = status.Why{Reason: status.NothingToStart}

func check(t *testing.T, got, want status.Status) {
	t.Helper()
	if !reflect.DeepEqual(got, want) {
		t.Errorf("Autopilot status\n%+v\nwant\n%+v", got, want)
	}
}

func TestOffWhenTheProjectHasAutopilotOff(t *testing.T) {
	got := statusOf(t, "login", status.Input{On: false, Features: []tracker.Feature{feature("login")}})
	check(t, got, want(status.Off, func(s *status.Status) { s.Reason = status.AutopilotOff }))
}

func TestOffWhenTheFeatureIsNotInNow(t *testing.T) {
	for _, on := range []bool{true, false} {
		got := statusOf(t, "login", status.Input{On: on, Features: []tracker.Feature{feature("login", inGroup("next"))}})
		check(t, got, want(status.Off, func(s *status.Status) { s.Reason = status.NotInNow }))
	}
}

func TestIdleInNowWithNothingDoneYet(t *testing.T) {
	got := statusOf(t, "login", status.Input{On: true, Features: []tracker.Feature{feature("login")}})
	check(t, got, idle(nothingToStart))
}

func TestRunningWhileTheSkillsSessionWorks(t *testing.T) {
	got := statusOf(t, "login", status.Input{On: true,
		Features: []tracker.Feature{feature("login")},
		History:  []autopilot.Event{skill("login", "11", "implement", "s1", t0)},
		Sessions: []session.Summary{sess("s1", session.Working)},
	})
	check(t, got, want(status.Running, func(s *status.Status) {
		s.Skill, s.Ticket, s.Session = "implement", "11", "s1"
	}))
}

// A turn keeps running after Autopilot is turned off or the Feature leaves
// Now; it ends by itself (ADR-0013).
func TestRunningEvenWithAutopilotOffAndOutsideNow(t *testing.T) {
	got := statusOf(t, "login", status.Input{On: false,
		Features: []tracker.Feature{feature("login", inGroup("later"))},
		History:  []autopilot.Event{skill("login", "11", "implement", "s1", t0)},
		Sessions: []session.Summary{sess("s1", session.Waiting)},
	})
	if got.Kind != status.Running {
		t.Errorf("kind %s, want running", got.Kind)
	}
}

// A Feature moved out of Now keeps running until its turn ends, marked
// "Session running outside Now"; then it is off like any Feature outside
// Now (#204, ADR-0013).
func TestRunningOutsideNowUntilTheTurnEnds(t *testing.T) {
	s := skill("login", "11", "implement", "s1", t0)
	in := status.Input{On: true,
		Features: []tracker.Feature{feature("login", inGroup("next"))},
		History:  []autopilot.Event{s},
		Sessions: []session.Summary{sess("s1", session.Working)},
	}
	check(t, statusOf(t, "login", in), want(status.Running, func(s *status.Status) {
		s.Skill, s.Ticket, s.Session, s.OutsideNow = "implement", "11", "s1", true
	}))

	for _, end := range []struct {
		name    string
		history []autopilot.Event
		state   string
	}{
		{"asking", []autopilot.Event{s, classified(s, classify.Asking, t1), stop(s, string(classify.Asking), t1)}, session.Waiting},
		{"stuck", []autopilot.Event{s, classified(s, classify.Stuck, t1), stop(s, string(classify.Stuck), t1)}, session.Idle},
		{"done", []autopilot.Event{s, classified(s, classify.Done, t1)}, session.Idle},
		{"exited", []autopilot.Event{s}, session.Exited},
	} {
		t.Run(end.name, func(t *testing.T) {
			in.History, in.Sessions = end.history, []session.Summary{sess("s1", end.state)}
			check(t, statusOf(t, "login", in), want(status.Off, func(s *status.Status) { s.Reason = status.NotInNow }))
		})
	}
}

func TestARunningTurnInNowIsNotMarkedOutsideNow(t *testing.T) {
	got := statusOf(t, "login", status.Input{On: true,
		Features: []tracker.Feature{feature("login")},
		History:  []autopilot.Event{skill("login", "11", "implement", "s1", t0)},
		Sessions: []session.Summary{sess("s1", session.Working)},
	})
	if got.Kind != status.Running || got.OutsideNow {
		t.Errorf("kind %s outsideNow %v, want running in Now", got.Kind, got.OutsideNow)
	}
}

func TestIdleOnceTheTurnEndedDone(t *testing.T) {
	s := skill("login", "11", "implement", "s1", t0)
	got := statusOf(t, "login", status.Input{On: true,
		Features: []tracker.Feature{feature("login")},
		History:  []autopilot.Event{s, classified(s, classify.Done, t1)},
		Sessions: []session.Summary{sess("s1", session.Idle)},
	})
	check(t, got, idle(nothingToStart))
}

func TestWaitingWhenTheTurnEndedAsking(t *testing.T) {
	s := skill("login", "11", "implement", "s1", t0)
	got := statusOf(t, "login", status.Input{On: true,
		Features: []tracker.Feature{feature("login")},
		History:  []autopilot.Event{s, classified(s, classify.Asking, t1), stop(s, "asking", t1)},
		Sessions: []session.Summary{sess("s1", session.Waiting)},
	})
	check(t, got, want(status.Waiting, func(s *status.Status) {
		s.Skill, s.Ticket, s.Session, s.Reason = "implement", "11", "s1", status.Asking
	}))
}

// The user answered in the Session, or closed it: the Stop point is gone.
func TestAVerdictStopEndsWhenItsSessionIsClosed(t *testing.T) {
	s := skill("login", "11", "implement", "s1", t0)
	got := statusOf(t, "login", status.Input{On: true,
		Features: []tracker.Feature{feature("login")},
		History:  []autopilot.Event{s, classified(s, classify.Stuck, t1), stop(s, "stuck", t1)},
	})
	check(t, got, idle(nothingToStart))
}

// An unapproved Spec in Now is the Approve spec Stop point, whether or not
// Autopilot has recorded it yet; its next step is to-tickets
// (tracker.FeatureStep at StageSpec).
func TestWaitingAtSpecApprovalFromTheTracker(t *testing.T) {
	got := statusOf(t, "login", status.Input{On: true, Features: []tracker.Feature{feature("login", atSpec(false))}})
	check(t, got, want(status.Waiting, func(s *status.Status) {
		s.Skill, s.Reason = "to-tickets", status.SpecApproval
	}))
}

func TestARecordedSpecApprovalEndsOnceTheSpecIsApproved(t *testing.T) {
	st := autopilot.Event{Step: autopilot.Step{Project: proj, Feature: "login", Skill: "to-tickets"}, Kind: autopilot.KindStop,
		Reason: autopilot.ReasonSpecApproval, Time: t0}
	got := statusOf(t, "login", status.Input{On: true,
		Features: []tracker.Feature{feature("login", atSpec(true))},
		History:  []autopilot.Event{st},
	})
	check(t, got, idle(nothingToStart))
}

func TestWaitingAtMergeUntilTheTicketLeavesReview(t *testing.T) {
	s := skill("login", "11", "code-review", "s1", t0)
	h := []autopilot.Event{s, classified(s, classify.Done, t1), stop(s, autopilot.ReasonMerge, t2)}
	got := statusOf(t, "login", status.Input{On: true,
		Features: []tracker.Feature{feature("login", atReview)},
		History:  h, Sessions: []session.Summary{sess("s1", session.Idle)},
	})
	check(t, got, want(status.Waiting, func(s *status.Status) {
		s.Skill, s.Ticket, s.Session, s.Reason = "code-review", "11", "s1", status.Merge
	}))

	merged := feature("login")
	merged.Tickets[0].Closed, merged.Tickets[0].Stage = true, tracker.StageShipped
	got = statusOf(t, "login", status.Input{On: true, Features: []tracker.Feature{merged}, History: h})
	if got.Kind != status.Idle {
		t.Errorf("after the merge: kind %s, want idle", got.Kind)
	}
}

// Autopilot's own Update branch (#294) is no step: the Ticket it updated
// still waits for the user's merge.
func TestAnUpdateBranchLeavesTheFeatureWaitingAtItsStopPoint(t *testing.T) {
	s := skill("login", "11", "code-review", "s1", t0)
	updated := autopilot.Event{Step: autopilot.Step{Project: proj, Feature: "login", Ticket: "11"},
		Kind: autopilot.KindUpdateBranch, Time: t2, PR: 5}
	got := statusOf(t, "login", status.Input{On: true,
		Features: []tracker.Feature{feature("login", atReview)},
		History:  []autopilot.Event{s, classified(s, classify.Done, t1), stop(s, autopilot.ReasonMerge, t2), updated},
		Sessions: []session.Summary{sess("s1", session.Idle)},
	})
	check(t, got, want(status.Waiting, func(s *status.Status) {
		s.Skill, s.Ticket, s.Session, s.Reason = "code-review", "11", "s1", status.Merge
	}))
}

// Stuck after rework (#113): Autopilot starts nothing more for the Ticket,
// so it waits while the Ticket is open at Review, even once the user has
// closed its Session to take the work over.
func TestStuckAfterReworkWaitsUntilTheTicketLeavesReview(t *testing.T) {
	s := skill("login", "11", "code-review", "s1", t0)
	s.Round = autopilot.MaxReworkRounds
	h := []autopilot.Event{s, classified(s, classify.Changes, t1), stop(s, autopilot.ReasonRework, t1)}
	got := statusOf(t, "login", status.Input{On: true, Features: []tracker.Feature{feature("login", atReview)}, History: h})
	check(t, got, want(status.Waiting, func(s *status.Status) {
		s.Skill, s.Ticket, s.Session, s.Reason = "code-review", "11", "s1", status.Rework
	}))

	merged := feature("login")
	merged.Tickets[0].Closed, merged.Tickets[0].Stage = true, tracker.StageShipped
	got = statusOf(t, "login", status.Input{On: true, Features: []tracker.Feature{merged}, History: h})
	if got.Kind != status.Idle {
		t.Errorf("after the merge: kind %s, want idle", got.Kind)
	}
}

// A Session that exits before its turn ends waits for the user at once,
// before Autopilot's next look records the Stop point.
func TestWaitingWhenTheSessionExitsMidTurn(t *testing.T) {
	got := statusOf(t, "login", status.Input{On: true,
		Features: []tracker.Feature{feature("login")},
		History:  []autopilot.Event{skill("login", "11", "implement", "s1", t0)},
		Sessions: []session.Summary{sess("s1", session.Exited)},
	})
	check(t, got, want(status.Waiting, func(s *status.Status) {
		s.Skill, s.Ticket, s.Session, s.Reason = "implement", "11", "s1", status.Exited
	}))
}

// Closing the exited Session hands the step back to the user: nothing waits.
func TestIdleOnceTheExitedSessionIsClosed(t *testing.T) {
	s := skill("login", "11", "implement", "s1", t0)
	got := statusOf(t, "login", status.Input{On: true,
		Features: []tracker.Feature{feature("login")},
		History:  []autopilot.Event{s, stop(s, autopilot.ReasonExited, t1)},
	})
	check(t, got, idle(nothingToStart))
}

func TestFailedWhenASkillDidNotStart(t *testing.T) {
	got := statusOf(t, "login", status.Input{On: true,
		Features: []tracker.Feature{feature("login")},
		History:  []autopilot.Event{failed("login", "11", "implement", "no Agent claude", t0)},
	})
	check(t, got, want(status.Failed, func(s *status.Status) {
		s.Skill, s.Ticket, s.Error = "implement", "11", "no Agent claude"
	}))
}

func retroDone() []autopilot.Event {
	s := autopilot.Event{Step: autopilot.Step{Project: proj, Feature: "login", Skill: "retro"}, Kind: autopilot.KindSkill, Time: t0, Session: "s9"}
	return []autopilot.Event{s, classified(s, classify.Done, t1)}
}

func TestDoneOnceTheSpecIsClosedAndTheRetroEndedDone(t *testing.T) {
	got := statusOf(t, "login", status.Input{On: true,
		Features: []tracker.Feature{feature("login", shipped)},
		History:  retroDone(),
		Sessions: []session.Summary{sess("s9", session.Idle)},
	})
	check(t, got, want(status.Done))
}

// Done is a fact about the Feature: it holds after the Feature leaves Now
// or Autopilot is turned off.
func TestDoneHoldsOutsideNowAndWithAutopilotOff(t *testing.T) {
	got := statusOf(t, "login", status.Input{On: false,
		Features: []tracker.Feature{feature("login", shipped, inGroup("later"))},
		History:  retroDone(),
	})
	check(t, got, want(status.Done))
}

func TestNotDoneWhileTheRetroWaits(t *testing.T) {
	s := autopilot.Event{Step: autopilot.Step{Project: proj, Feature: "login", Skill: "retro"}, Kind: autopilot.KindSkill, Time: t0, Session: "s9"}
	got := statusOf(t, "login", status.Input{On: true,
		Features: []tracker.Feature{feature("login", shipped)},
		History:  []autopilot.Event{s, classified(s, classify.Asking, t1), stop(s, "asking", t1)},
		Sessions: []session.Summary{sess("s9", session.Waiting)},
	})
	if got.Kind != status.Waiting {
		t.Errorf("kind %s, want waiting", got.Kind)
	}
}

// A closed Spec whose last turn wasn't the retro is not done: an earlier
// Ticket's done turn says nothing about the retro.
func TestNotDoneWithoutTheRetro(t *testing.T) {
	s := skill("login", "11", "implement", "s1", t0)
	got := statusOf(t, "login", status.Input{On: true,
		Features: []tracker.Feature{feature("login", shipped)},
		History:  []autopilot.Event{s, classified(s, classify.Done, t1)},
	})
	if got.Kind != status.Idle {
		t.Errorf("kind %s, want idle", got.Kind)
	}
}

// Each Feature reads its own history: another Feature's events, or another
// Project's, don't count.
func TestEachFeatureHasItsOwnStatus(t *testing.T) {
	other := skill("search", "", "to-tickets", "s2", t1)
	foreign := skill("login", "11", "implement", "s3", t1)
	foreign.Project = "/elsewhere"
	got := status.Of(status.Input{Project: proj, On: true,
		Features: []tracker.Feature{feature("login"), feature("search")},
		History:  []autopilot.Event{other, foreign},
		Sessions: []session.Summary{sess("s2", session.Working), sess("s3", session.Working)},
	})
	if len(got) != 2 {
		t.Fatalf("got %d Autopilot statuses, want 2: %+v", len(got), got)
	}
	if got[0].Feature != "login" || got[0].Kind != status.Idle {
		t.Errorf("login: %+v, want idle", got[0])
	}
	if got[1].Feature != "search" || got[1].Kind != status.Running {
		t.Errorf("search: %+v, want running", got[1])
	}
}

// Without the tracker (gh failed) a Feature with a running turn still
// shows it.
func TestARunningTurnShowsWithoutTheTracker(t *testing.T) {
	got := status.Of(status.Input{Project: proj, On: true, NoBoard: true,
		History:  []autopilot.Event{skill("login", "11", "implement", "s1", t0)},
		Sessions: []session.Summary{sess("s1", session.Working)},
	})
	if len(got) != 1 || got[0].Kind != status.Running {
		t.Errorf("got %+v, want login running", got)
	}
}

// Since is when the Autopilot status last changed, not when the history
// last did: Stamp keeps it while nothing changes and sets it on a change.

func TestStampSetsTheTimeOfAWaitThatComesFromTheTracker(t *testing.T) {
	next := []status.Status{want(status.Waiting, func(s *status.Status) { s.Skill, s.Reason = "to-tickets", status.SpecApproval })}
	got := status.Stamp(nil, next, t2)
	if !got[0].Since.Equal(t2) {
		t.Errorf("since %v, want %v", got[0].Since, t2)
	}
}

func TestStampKeepsTheTimeWhileTheStatusStaysTheSame(t *testing.T) {
	waiting := want(status.Waiting, func(s *status.Status) { s.Skill, s.Ticket, s.Reason = "code-review", "11", status.Merge })
	prev := status.Stamp(nil, []status.Status{waiting}, t1)
	got := status.Stamp(prev, []status.Status{waiting}, t2)
	if !got[0].Since.Equal(t1) {
		t.Errorf("since %v, want it kept at %v", got[0].Since, t1)
	}
}

func TestStampSetsANewTimeWhenAMergeWaitTurnsIdle(t *testing.T) {
	waiting := want(status.Waiting, func(s *status.Status) { s.Skill, s.Ticket, s.Reason = "code-review", "11", status.Merge })
	prev := status.Stamp(nil, []status.Status{waiting}, t1)
	got := status.Stamp(prev, []status.Status{want(status.Idle)}, t2)
	if got[0].Kind != status.Idle || !got[0].Since.Equal(t2) {
		t.Errorf("got %+v, want idle since %v", got[0], t2)
	}
}

func TestStampDoesNotChangeItsInput(t *testing.T) {
	next := []status.Status{want(status.Idle)}
	_ = status.Stamp(nil, next, t2) // only next matters here
	if !next[0].Since.IsZero() {
		t.Errorf("Stamp changed its input: %+v", next[0])
	}
}

// The live pulse (#205): a running Autopilot status carries the tool call
// its Session is on, and the next tool call replaces it.
func TestRunningCarriesTheSessionsCurrentToolCall(t *testing.T) {
	in := status.Input{On: true,
		Features: []tracker.Feature{feature("login")},
		History:  []autopilot.Event{skill("login", "11", "implement", "s1", t0)},
	}
	for _, tool := range []string{"Read internal/acp/client.go", "Edit web/src/Board.tsx"} {
		s := sess("s1", session.Working)
		s.Tool = tool
		in.Sessions = []session.Summary{s}
		check(t, statusOf(t, "login", in), want(status.Running, func(s *status.Status) {
			s.Skill, s.Ticket, s.Session, s.Tool = "implement", "11", "s1", tool
		}))
	}
}

// Only a running Autopilot status shows a tool call: at a Stop point the
// turn has ended, whatever the Session still remembers.
func TestAWaitingStatusCarriesNoToolCall(t *testing.T) {
	s := skill("login", "11", "implement", "s1", t0)
	waiting := sess("s1", session.Waiting)
	waiting.Tool = "Read internal/acp/client.go"
	got := statusOf(t, "login", status.Input{On: true,
		Features: []tracker.Feature{feature("login")},
		History:  []autopilot.Event{s, classified(s, classify.Asking, t1), stop(s, "asking", t1)},
		Sessions: []session.Summary{waiting},
	})
	if got.Kind != status.Waiting || got.Tool != "" {
		t.Errorf("got %+v, want waiting with no tool call", got)
	}
}

// A new tool call is not a new Autopilot status: Since stays while the
// turn moves on to its next tool call.
func TestStampKeepsTheTimeWhenOnlyTheToolCallChanges(t *testing.T) {
	running := want(status.Running, func(s *status.Status) {
		s.Skill, s.Ticket, s.Session, s.Tool = "implement", "11", "s1", "Read internal/acp/client.go"
	})
	prev := status.Stamp(nil, []status.Status{running}, t1)
	running.Tool = "Edit web/src/Board.tsx"
	got := status.Stamp(prev, []status.Status{running}, t2)
	if !got[0].Since.Equal(t1) || got[0].Tool != "Edit web/src/Board.tsx" {
		t.Errorf("got %+v, want the new tool call since %v", got[0], t1)
	}
}

// Idle says why (#560, ADR-0017): an idle Feature carries one idle
// reason, the first that applies, and every reason that applies, in the
// order of GLOSSARY.md, Autopilot status.

var (
	updating    = status.Why{Reason: status.Updating}
	mergeWaits  = status.Why{Reason: status.MergeWaits, Ticket: "11", PR: 5}
	blockedBy11 = status.Why{Reason: status.Blocked, Ticket: "12", Blocker: "11"}
	allClosed   = status.Why{Reason: status.AllTicketsClosed}
	// busyWithSearch: Feature search's Autopilot turn takes the turn slot.
	busyWithSearch = status.Why{Reason: status.ProjectBusy, Features: []string{"search"}}
)

// searchHolds gives Feature search a turn that still runs: it takes the
// Project's one turn slot.
func searchHolds(in *status.Input) { runs("search")(in) }

// runs gives Feature id a turn that still runs, started after those in has.
func runs(id string) func(*status.Input) {
	return func(in *status.Input) {
		s := skill(id, "21", "implement", "run-"+id, t0)
		in.Actions = append(in.Actions, autopilot.Action{Step: s.Step, Time: t0, Session: s.Session})
		in.History = append(in.History, s)
		in.Sessions = append(in.Sessions, sess(s.Session, session.Working))
	}
}

// prOpenedByHand puts Ticket 11 at Review with an Open PR #5 whose checks
// passed. No Autopilot turn ran on it, so no Stop point holds it: the
// user opened it by hand.
func prOpenedByHand(f *tracker.Feature) {
	f.Tickets[0].Stage = tracker.StageReview
	f.Tickets[0].PRs = []tracker.PRRecord{{Number: 5, State: tracker.PROpen, Checks: tracker.ChecksPassed}}
}

// ticket12BlockedBy11 adds Ticket 12, not started, which waits for the
// open Ticket 11.
func ticket12BlockedBy11(f *tracker.Feature) {
	f.Tickets = append(f.Tickets, tracker.Ticket{Number: "12", Stage: tracker.StageTickets, Label: tracker.ReadyLabel,
		Blockers: []tracker.Blocker{{Number: "11", Known: true, Open: true}}})
}

func allTicketsClosed(f *tracker.Feature) {
	f.Tickets[0].Closed, f.Tickets[0].Stage = true, tracker.StageShipped
}

func TestIdleSaysAPROpenedByHandWaitsForYourMerge(t *testing.T) {
	got := statusOf(t, "login", status.Input{On: true, Features: []tracker.Feature{feature("login", prOpenedByHand)}})
	check(t, got, idle(mergeWaits))
}

// A PR whose checks still run, or that is a Draft, is not the user's to
// merge yet.
func TestAPRThatIsNotReadyDoesNotWaitForYourMerge(t *testing.T) {
	for name, mod := range map[string]func(*tracker.PRRecord){
		"checks running": func(p *tracker.PRRecord) { p.Checks = tracker.ChecksRunning },
		"draft":          func(p *tracker.PRRecord) { p.State = tracker.PRDraft },
		"conflicts":      func(p *tracker.PRRecord) { p.Merge = tracker.MergeDirty },
	} {
		t.Run(name, func(t *testing.T) {
			f := feature("login", prOpenedByHand)
			mod(&f.Tickets[0].PRs[0])
			check(t, statusOf(t, "login", status.Input{On: true, Features: []tracker.Feature{f}}), idle(nothingToStart))
		})
	}
}

func TestIdleSaysATicketIsBlockedByAnOpenBlocker(t *testing.T) {
	got := statusOf(t, "login", status.Input{On: true, Features: []tracker.Feature{feature("login", ticket12BlockedBy11)}})
	check(t, got, idle(blockedBy11))
}

func TestAClosedBlockerBlocksNothing(t *testing.T) {
	f := feature("login", ticket12BlockedBy11)
	f.Tickets[1].Blockers[0].Open = false
	check(t, statusOf(t, "login", status.Input{On: true, Features: []tracker.Feature{f}}), idle(nothingToStart))
}

func TestIdleSaysAllTicketsClosedWhileTheSpecIsOpen(t *testing.T) {
	got := statusOf(t, "login", status.Input{On: true, Features: []tracker.Feature{feature("login", allTicketsClosed)}})
	check(t, got, idle(allClosed))
}

func TestIdleSaysNothingToStartWhenNoOtherReasonApplies(t *testing.T) {
	got := statusOf(t, "login", status.Input{On: true, Features: []tracker.Feature{feature("login")}})
	check(t, got, idle(nothingToStart))
}

// One sub-test per pair pins the order: updating > merge waits > blocked
// > branch with no Session > Project busy > nothing to start, for a
// Feature with no Startable Ticket.
func TestTheIdleReasonIsTheFirstThatApplies(t *testing.T) {
	reasons := []struct {
		why status.Why
		set func(*status.Input)
	}{
		{updating, func(in *status.Input) { in.Updating = true }},
		{mergeWaits, func(in *status.Input) { prOpenedByHand(&in.Features[0]) }},
		{blockedBy11, func(in *status.Input) { ticket12BlockedBy11(&in.Features[0]) }},
		{noSession11, func(in *status.Input) {
			in.NoSession = append(in.NoSession, branchWithNoSession("login", "11", false))
		}},
		{busyWithSearch, searchHolds},
		{nothingToStart, func(*status.Input) {}},
	}
	for i, first := range reasons {
		for _, later := range reasons[i+1:] {
			t.Run(string(first.why.Reason)+" before "+string(later.why.Reason), func(t *testing.T) {
				in := status.Input{On: true, Features: []tracker.Feature{feature("login")}}
				later.set(&in)
				first.set(&in)
				got := statusOf(t, "login", in)
				if got.Kind != status.Idle || got.Reason != first.why.Reason || !reflect.DeepEqual(got.Why, first.why) {
					t.Errorf("got %+v, want idle with reason %+v", got, first.why)
				}
			})
		}
	}
}

func TestTheReasonsListEveryIdleReasonThatAppliesInOrder(t *testing.T) {
	in := status.Input{On: true, Updating: true,
		Features: []tracker.Feature{feature("login", prOpenedByHand, ticket12BlockedBy11)}}
	searchHolds(&in)
	got := statusOf(t, "login", in)
	check(t, got, idle(updating, mergeWaits, blockedBy11, busyWithSearch))
	if len(got.Reasons) == 0 || !reflect.DeepEqual(got.Reasons[0], got.Why) {
		t.Errorf("first of the reasons %+v, want the idle reason %+v", got.Reasons, got.Why)
	}
}

// A Feature that waits at a Stop point is not idle: it has no idle
// reasons, even when one would apply.
func TestAWaitingFeatureHasNoIdleReasons(t *testing.T) {
	got := statusOf(t, "login", status.Input{On: true,
		Features: []tracker.Feature{feature("login", atSpec(false))}})
	if got.Kind != status.Waiting || !reflect.DeepEqual(got.Why, status.Why{}) || got.Reasons != nil {
		t.Errorf("got %+v, want waiting with no idle reasons", got)
	}
}

func TestStampKeepsTheTimeWhileTheIdleReasonsStayTheSame(t *testing.T) {
	prev := status.Stamp(nil, []status.Status{idle(mergeWaits, blockedBy11)}, t1)
	// A new read gives new slices with the same reasons.
	got := status.Stamp(prev, []status.Status{idle(mergeWaits, blockedBy11)}, t2)
	if !got[0].Since.Equal(t1) {
		t.Errorf("since %v, want it kept at %v", got[0].Since, t1)
	}
}

func TestStampSetsANewTimeWhenTheIdleReasonsChange(t *testing.T) {
	prev := status.Stamp(nil, []status.Status{idle(mergeWaits, blockedBy11)}, t1)
	got := status.Stamp(prev, []status.Status{idle(mergeWaits)}, t2)
	if !got[0].Since.Equal(t2) {
		t.Errorf("since %v, want %v", got[0].Since, t2)
	}
}

// Project busy with #N (#562): another Feature's Autopilot turn takes the
// turn slot, so this one waits. Which one does comes from the Actions, read by
// the Autopilot decision (autopilot.Decide); the rows of its table test
// cover the holder itself.

func TestIdleSaysTheProjectIsBusyWithTheFeatureThatHoldsIt(t *testing.T) {
	in := status.Input{On: true, Features: []tracker.Feature{feature("login"), feature("search")}}
	searchHolds(&in)
	check(t, statusOf(t, "login", in), idle(busyWithSearch))
}

// A turn that waits at a question takes no turn slot (#351): while nothing
// runs, no other Feature is busy with it, and a running turn is the only
// one the reason names.
func TestAFeatureThatWaitsAtAQuestionMakesNoOtherFeatureBusy(t *testing.T) {
	asks := skill("audit", "31", "implement", "s1", t0)
	in := status.Input{On: true, Features: []tracker.Feature{feature("audit"), feature("login"), feature("search")},
		Actions:  []autopilot.Action{{Step: asks.Step, Time: t0, Session: "s1", Verdict: classify.Asking}},
		History:  []autopilot.Event{asks, classified(asks, classify.Asking, t1), stop(asks, string(classify.Asking), t1)},
		Sessions: []session.Summary{sess("s1", session.Waiting)}}
	check(t, statusOf(t, "login", in), idle(nothingToStart))

	searchHolds(&in)
	check(t, statusOf(t, "login", in), idle(busyWithSearch))
	if got := statusOf(t, "audit", in); got.Kind != status.Waiting || got.Reason != status.Asking || got.Session != "s1" {
		t.Errorf("audit %+v, want still waiting at its question while search runs", got)
	}
}

// With several turns at once, Project busy names every Feature whose turn
// runs, lowest issue number first, whichever turn started first (#353). A
// Feature of the local tracker has a name for an id: names go by name.
func TestProjectBusyListsEveryRunningFeatureInAscendingOrder(t *testing.T) {
	busyWith := func(ids ...string) status.Why {
		return status.Why{Reason: status.ProjectBusy, Features: ids}
	}
	for _, c := range []struct {
		name    string
		limit   int
		started []string // the Features whose turns run, first started first
		want    status.Why
	}{
		{"numbers", 2, []string{"10", "20"}, busyWith("10", "20")},
		{"numbers by value", 3, []string{"10", "100", "9"}, busyWith("9", "10", "100")},
		{"names", 2, []string{"audit", "search"}, busyWith("audit", "search")},
		{"a turn slot is free", 3, []string{"10", "20"}, nothingToStart},
	} {
		t.Run(c.name, func(t *testing.T) {
			in := status.Input{On: true, TurnLimit: c.limit, Features: []tracker.Feature{feature("login")}}
			for _, id := range c.started {
				in.Features = append(in.Features, feature(id))
				runs(id)(&in)
			}
			check(t, statusOf(t, "login", in), idle(c.want))
		})
	}
}

// Two running Features leave the order of the reasons as it is with one.
func TestTheOrderOfTheReasonsHoldsWithTwoRunningFeatures(t *testing.T) {
	in := status.Input{On: true, TurnLimit: 2,
		Features:  []tracker.Feature{feature("login", prOpenedByHand, ticket12BlockedBy11), feature("10"), feature("20")},
		NoSession: []autopilot.NoSession{branchWithNoSession("login", "11", false)}}
	runs("10")(&in)
	runs("20")(&in)
	check(t, statusOf(t, "login", in), idle(mergeWaits, blockedBy11, noSession11,
		status.Why{Reason: status.ProjectBusy, Features: []string{"10", "20"}}))
}

// Only an idle Feature says the Project is busy: a Stop point stays as it
// is.
func TestProjectBusyIsOnlyAnIdleReason(t *testing.T) {
	in := status.Input{On: true, Features: []tracker.Feature{feature("login", atSpec(false)), feature("search")}}
	searchHolds(&in)
	got := statusOf(t, "login", in)
	if got.Kind != status.Waiting || got.Reasons != nil {
		t.Errorf("got %+v, want waiting at Approve spec with no idle reasons", got)
	}
}

// A Feature with a Startable Ticket would start it but for the hold, so
// Project busy is its first reason, before a blocked Ticket and a branch
// with no Session (#675).
func TestProjectBusyComesBeforeBlockedWhenATicketIsStartable(t *testing.T) {
	startable13 := func(f *tracker.Feature) {
		f.Tickets = append(f.Tickets, tracker.Ticket{Number: "13", Stage: tracker.StageTickets, Label: tracker.ReadyLabel, Startable: true})
	}
	in := status.Input{On: true,
		Features:  []tracker.Feature{feature("login", ticket12BlockedBy11, startable13), feature("search")},
		NoSession: []autopilot.NoSession{branchWithNoSession("login", "11", false)}}
	searchHolds(&in)
	check(t, statusOf(t, "login", in), idle(busyWithSearch, blockedBy11, noSession11))
}

// A turn that ended asking, or whose Session exited, no longer waits once
// the board shows its Ticket closed: the runner no longer holds the
// Project for it (#674), so the badge doesn't say waiting either (#675).
func TestAnEndedTurnOfAClosedTicketDoesNotWait(t *testing.T) {
	s := skill("login", "11", "implement", "s1", t0)
	for _, c := range []struct {
		name    string
		history []autopilot.Event
		state   string
	}{
		{"asking", []autopilot.Event{s, classified(s, classify.Asking, t1), stop(s, string(classify.Asking), t1)}, session.Waiting},
		{"exited", []autopilot.Event{s}, session.Exited},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := feature("login", ticket12BlockedBy11)
			f.Tickets[0].Closed, f.Tickets[0].Stage = true, tracker.StageShipped
			f.Tickets[1].Blockers[0].Open = false
			got := statusOf(t, "login", status.Input{On: true, Features: []tracker.Feature{f},
				History: c.history, Sessions: []session.Summary{sess("s1", c.state)}})
			check(t, got, idle(nothingToStart))
		})
	}
}

// A Ticket the board doesn't list leaves the wait as it is, as the runner
// holds then.
func TestAnEndedTurnOfATicketMissingFromTheBoardStillWaits(t *testing.T) {
	s := skill("login", "99", "implement", "s1", t0)
	got := statusOf(t, "login", status.Input{On: true, Features: []tracker.Feature{feature("login")},
		History: []autopilot.Event{s}, Sessions: []session.Summary{sess("s1", session.Exited)}})
	check(t, got, want(status.Waiting, func(st *status.Status) {
		st.Skill, st.Ticket, st.Session, st.Reason = "implement", "99", "s1", status.Exited
	}))
}

// A Feature whose ended turn holds it waits there, as the runner sees it
// (the Feature's latest Action): with that turn's Session and why, even
// when its latest history event is about another Ticket (#675).
func TestAFeatureHeldByItsEndedTurnWaitsWithItsSession(t *testing.T) {
	review := skill("login", "11", "code-review", "s1", t0)
	// A later Stop point of Ticket 12, which no longer holds: Ticket 12
	// left Review. It is the Feature's latest history event.
	later := stop(skill("login", "12", "code-review", "s2", t1), autopilot.ReasonMerge, t2)
	for _, c := range []struct {
		name    string
		history []autopilot.Event
		verdict classify.Verdict
		reason  status.Reason
	}{
		{"asking", []autopilot.Event{review, classified(review, classify.Asking, t1), stop(review, string(classify.Asking), t1), later}, classify.Asking, status.Asking},
		{"exited", []autopilot.Event{review, later}, "", status.Exited},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := feature("login")
			f.Tickets = append(f.Tickets, tracker.Ticket{Number: "12", Closed: true, Stage: tracker.StageShipped})
			got := statusOf(t, "login", status.Input{On: true, Features: []tracker.Feature{f},
				History:  c.history,
				Actions:  []autopilot.Action{{Step: review.Step, Time: t0, Session: "s1", Verdict: c.verdict}},
				Sessions: []session.Summary{sess("s1", session.Exited)}})
			check(t, got, want(status.Waiting, func(s *status.Status) {
				s.Skill, s.Ticket, s.Session, s.Reason = "code-review", "11", "s1", c.reason
			}))
		})
	}
}

// A Branch with no Session (#563, ADR-0017): a Ticket whose branch has
// commits that are not merged, with no live Session in its Worktree and no
// open PR. Input.NoSession comes from the check the runner makes before it
// resumes one (autopilot.Runner.NoSessions), so the two can't disagree.

var (
	noSession11 = status.Why{Reason: status.NoSession, Ticket: "11"}
	// inAgentWorktree13: Ticket 13's branch is checked out in an Agent
	// worktree, which Autopilot never resumes.
	inAgentWorktree13 = status.Why{Reason: status.AgentWorktree, Ticket: "13"}
)

func branchWithNoSession(feature, ticket string, agent bool) autopilot.NoSession {
	return autopilot.NoSession{Feature: feature, Ticket: ticket, Branch: ticket + "-form", Head: "c0ffee", Agent: agent}
}

func TestIdleSaysATicketHasABranchButNoSession(t *testing.T) {
	got := statusOf(t, "login", status.Input{On: true, Features: []tracker.Feature{feature("login")},
		NoSession: []autopilot.NoSession{branchWithNoSession("login", "11", false)}})
	check(t, got, idle(noSession11))
}

func TestIdleSaysATicketsBranchIsInAnAgentWorktree(t *testing.T) {
	got := statusOf(t, "login", status.Input{On: true, Features: []tracker.Feature{feature("login")},
		NoSession: []autopilot.NoSession{branchWithNoSession("login", "13", true)}})
	check(t, got, idle(inAgentWorktree13))
}

// Another Feature's branch is that Feature's reason, not this one's.
func TestABranchWithNoSessionOfAnotherFeatureIsNotThisOnesReason(t *testing.T) {
	got := statusOf(t, "login", status.Input{On: true, Features: []tracker.Feature{feature("login"), feature("search")},
		NoSession: []autopilot.NoSession{branchWithNoSession("search", "11", false)}})
	check(t, got, idle(nothingToStart))
}

// After a resume that made no progress, the runner records the Stop point
// with no Session: the Feature is idle, and says why.
func TestAResumeThatMadeNoProgressLeavesTheFeatureIdleWithTheNoSessionReason(t *testing.T) {
	resume := skill("login", "11", "implement", "s1", t0)
	resume.Resume = "c0ffee"
	got := statusOf(t, "login", status.Input{On: true, Features: []tracker.Feature{feature("login")},
		History: []autopilot.Event{resume, classified(resume, classify.Done, t1),
			{Step: resume.Step, Kind: autopilot.KindStop, Reason: autopilot.ReasonNoSession, Time: t2}},
		NoSession: []autopilot.NoSession{branchWithNoSession("login", "11", false)}})
	check(t, got, idle(noSession11))
}

// One sub-test per pair pins the order: blocked > no Session > Project
// busy, with the Agent worktree reason right after no Session, for a
// Feature with no Startable Ticket.
func TestABranchWithNoSessionComesAfterBlockedAndBeforeProjectBusy(t *testing.T) {
	reasons := []struct {
		why status.Why
		set func(*status.Input)
	}{
		{blockedBy11, func(in *status.Input) { ticket12BlockedBy11(&in.Features[0]) }},
		{noSession11, func(in *status.Input) {
			in.NoSession = append(in.NoSession, branchWithNoSession("login", "11", false))
		}},
		{inAgentWorktree13, func(in *status.Input) {
			in.NoSession = append(in.NoSession, branchWithNoSession("login", "13", true))
		}},
		{busyWithSearch, searchHolds},
	}
	for i, first := range reasons {
		for _, later := range reasons[i+1:] {
			t.Run(string(first.why.Reason)+" before "+string(later.why.Reason), func(t *testing.T) {
				in := status.Input{On: true, Features: []tracker.Feature{feature("login")}}
				later.set(&in)
				first.set(&in)
				got := statusOf(t, "login", in)
				if got.Kind != status.Idle || !reflect.DeepEqual(got.Why, first.why) {
					t.Errorf("got %+v, want idle with reason %+v", got, first.why)
				}
				if len(got.Reasons) != 2 || !reflect.DeepEqual(got.Reasons[1], later.why) {
					t.Errorf("reasons %+v, want %+v then %+v", got.Reasons, first.why, later.why)
				}
			})
		}
	}
}
