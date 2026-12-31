package autopilot_test

import (
	"reflect"
	"testing"
	"time"

	"github.com/philipsahli/fullharness/internal/autopilot"
	"github.com/philipsahli/fullharness/internal/classify"
	"github.com/philipsahli/fullharness/internal/session"
	"github.com/philipsahli/fullharness/internal/tracker"
)

// The Autopilot decision (ADR 0030): a pure function over one Project's
// snapshot, so its rules are table rows here, not end-to-end tests
// (CODING_STANDARDS.md, "Tests go through the API", which names
// autopilot.Decide as an exception). The live layer (tool call,
// permission request) is the status package's and is not tested here.

const proj = "/repo"

var t0 = time.Date(2026, 12, 10, 10, 0, 0, 0, time.UTC)

// feature is a Feature in Now at Implementing with open Ticket 11.
func feature(id string, mod ...func(*tracker.Feature)) tracker.Feature {
	f := tracker.Feature{ID: id, Stage: tracker.StageImplementing, Roadmap: tracker.RoadmapNow, Approved: true,
		Tickets: []tracker.Ticket{{Number: "11", Stage: tracker.StageImplementing}}}
	for _, m := range mod {
		m(&f)
	}
	return f
}

func ticket11Closed(f *tracker.Feature) {
	f.Tickets[0].Closed, f.Tickets[0].Stage = true, tracker.StageShipped
}

func leftNow(f *tracker.Feature) { f.Roadmap = "next" }

// startable13BlockedTicket12 adds Ticket 12, blocked by 11, and Ticket
// 13, Startable.
func startable13BlockedTicket12(f *tracker.Feature) {
	f.Tickets = append(f.Tickets,
		tracker.Ticket{Number: "12", Stage: tracker.StageTickets, Blockers: []tracker.Blocker{{Number: "11", Open: true}}},
		tracker.Ticket{Number: "13", Stage: tracker.StageTickets, Label: tracker.ReadyLabel, Startable: true})
}

func step(feature, ticket, skill string) autopilot.Step {
	return autopilot.Step{Project: proj, Feature: feature, Ticket: ticket, Skill: skill}
}

// turn is the Action and the history of one turn of s in Session id that
// ended with verdict v ("" while it runs, or when its Session exited).
func turn(s autopilot.Step, id string, v classify.Verdict) (autopilot.Action, []autopilot.Event) {
	a := autopilot.Action{Step: s, Time: t0, Session: id, Verdict: v}
	h := []autopilot.Event{{Step: s, Kind: autopilot.KindSkill, Time: t0, Session: id}}
	if v != "" {
		a.VerdictAt = t0
		h = append(h, autopilot.Event{Step: s, Kind: autopilot.KindClassified, Time: t0, Session: id, Verdict: v})
		if v != classify.Done && v != classify.Changes {
			h = append(h, autopilot.Event{Step: s, Kind: autopilot.KindStop, Time: t0, Session: id, Reason: string(v)})
		}
	}
	return a, h
}

func sess(id, state string) session.Summary {
	return session.Summary{ID: id, Project: proj, State: state, Autopilot: true}
}

// snap is a Project with Autopilot on, turn limit 1, and these turns; a
// nil board is one that can't be read.
func snap(board []tracker.Feature, sessions []session.Summary, turns ...func() (autopilot.Action, []autopilot.Event)) autopilot.Snapshot {
	s := autopilot.Snapshot{Project: proj, On: true, TurnLimit: 1, Board: board, NoBoard: board == nil, Sessions: sessions, Now: t0}
	for _, t := range turns {
		a, h := t()
		s.Actions = append(s.Actions, a)
		s.History = append(s.History, h...)
	}
	return s
}

func ended(s autopilot.Step, id string, v classify.Verdict) func() (autopilot.Action, []autopilot.Event) {
	return func() (autopilot.Action, []autopilot.Event) { return turn(s, id, v) }
}

func status(feature string, kind autopilot.StatusKind, mod ...func(*autopilot.Status)) autopilot.Status {
	s := autopilot.Status{Project: proj, Feature: feature, Kind: kind}
	for _, m := range mod {
		m(&s)
	}
	return s
}

func waitsIn(s autopilot.Step, id string, r autopilot.Reason) func(*autopilot.Status) {
	return func(st *autopilot.Status) {
		st.Skill, st.Ticket, st.Session, st.Reason = s.Skill, s.Ticket, id, r
	}
}

func idle(feature string, reasons ...autopilot.Why) autopilot.Status {
	return status(feature, autopilot.StatusIdle, func(s *autopilot.Status) {
		s.Why, s.Reason, s.Reasons = reasons[0], reasons[0].Reason, reasons
	})
}

func busyWith(features ...string) autopilot.Why {
	return autopilot.Why{Reason: autopilot.ReasonProjectBusy, Features: features}
}

var (
	nothingToStart   = autopilot.Why{Reason: autopilot.ReasonNothingToStart}
	allTicketsClosed = autopilot.Why{Reason: autopilot.ReasonAllTicketsClosed}
)

func TestTheDecision(t *testing.T) {
	implement11 := step("login", "11", "implement")
	implement99 := step("login", "99", "implement")
	review11 := step("login", "11", "code-review")
	searchImplement := step("search", "11", "implement")
	for _, c := range []struct {
		name string
		in   autopilot.Snapshot
		// want is the Autopilot statuses, in board order; turns the turns
		// that hold their Feature (TestTheTurnOfEachFeature has the slots).
		want  []autopilot.Status
		turns []autopilot.Turn
		// record: the decision's Roadmap candidates are a list the runner
		// records now (#702); candidates, when set, is that list.
		record     bool
		candidates []autopilot.Candidate
	}{
		{
			name: "the holder waits with its Session and reason: asking",
			in: snap([]tracker.Feature{feature("login"), feature("search")}, []session.Summary{sess("s1", session.Waiting)},
				ended(implement11, "s1", classify.Asking)),
			want: []autopilot.Status{
				status("login", autopilot.StatusWaiting, waitsIn(implement11, "s1", autopilot.ReasonAsking)),
				idle("search", nothingToStart),
			},
			turns: []autopilot.Turn{{Step: implement11, Session: "s1", Reason: autopilot.ReasonAsking}},
		},
		{
			name: "the holder waits with its Session and reason: exited",
			in: snap([]tracker.Feature{feature("login"), feature("search")}, []session.Summary{sess("s1", session.Exited)},
				ended(implement11, "s1", "")),
			want: []autopilot.Status{
				status("login", autopilot.StatusWaiting, waitsIn(implement11, "s1", autopilot.ReasonExited)),
				idle("search", nothingToStart),
			},
			turns: []autopilot.Turn{{Step: implement11, Session: "s1", Reason: autopilot.ReasonExited}},
		},
		{
			// Login's latest event is about Ticket 12, so only its turn
			// says that it waits.
			name: "a Stop point shows on its Feature while another Feature's turn runs, and the Project is busy with that one only",
			in: func() autopilot.Snapshot {
				s := snap([]tracker.Feature{feature("login"), feature("search"), feature("audit")},
					[]session.Summary{sess("s1", session.Waiting), sess("s2", session.Working)},
					ended(implement11, "s1", classify.Asking), ended(searchImplement, "s2", ""))
				s.History = append(s.History, autopilot.Event{Step: step("login", "12", "code-review"),
					Kind: autopilot.KindUser, Time: t0, Answer: autopilot.AnswerLooksGood})
				return s
			}(),
			want: []autopilot.Status{
				status("login", autopilot.StatusWaiting, waitsIn(implement11, "s1", autopilot.ReasonAsking)),
				status("search", autopilot.StatusRunning, waitsIn(searchImplement, "s2", "")),
				idle("audit", busyWith("search")),
			},
			turns: []autopilot.Turn{{Step: searchImplement, Session: "s2", Running: true},
				{Step: implement11, Session: "s1", Reason: autopilot.ReasonAsking}},
		},
		{
			name: "project-busy comes before blocked when a Ticket is Startable",
			in: snap([]tracker.Feature{feature("login"), feature("search", startable13BlockedTicket12)}, []session.Summary{sess("s1", session.Working)},
				ended(implement11, "s1", "")),
			want: []autopilot.Status{
				status("login", autopilot.StatusRunning, waitsIn(implement11, "s1", "")),
				idle("search", busyWith("login"), autopilot.Why{Reason: autopilot.ReasonBlocked, Ticket: "12", Blocker: "11"}),
			},
			turns: []autopilot.Turn{{Step: implement11, Session: "s1", Running: true}},
		},
		{
			name: "blocked comes before project-busy when no Ticket is Startable",
			in: snap([]tracker.Feature{feature("login"), feature("search", func(f *tracker.Feature) {
				startable13BlockedTicket12(f)
				f.Tickets = f.Tickets[:2]
			})}, []session.Summary{sess("s1", session.Working)},
				ended(implement11, "s1", "")),
			want: []autopilot.Status{
				status("login", autopilot.StatusRunning, waitsIn(implement11, "s1", "")),
				idle("search", autopilot.Why{Reason: autopilot.ReasonBlocked, Ticket: "12", Blocker: "11"}, busyWith("login")),
			},
			turns: []autopilot.Turn{{Step: implement11, Session: "s1", Running: true}},
		},
		{
			name: "an ended turn of a closed Ticket neither waits nor holds: asking",
			in: snap([]tracker.Feature{feature("login", ticket11Closed), feature("search")}, []session.Summary{sess("s1", session.Waiting)},
				ended(implement11, "s1", classify.Asking)),
			want: []autopilot.Status{idle("login", allTicketsClosed), idle("search", nothingToStart)},
		},
		{
			name: "an ended turn of a closed Ticket neither waits nor holds: exited",
			in: snap([]tracker.Feature{feature("login", ticket11Closed), feature("search")}, []session.Summary{sess("s1", session.Exited)},
				ended(implement11, "s1", "")),
			want: []autopilot.Status{idle("login", allTicketsClosed), idle("search", nothingToStart)},
		},
		{
			name: "a still-running turn holds, also of a closed Ticket",
			in: snap([]tracker.Feature{feature("login", ticket11Closed), feature("search")}, []session.Summary{sess("s1", session.Working)},
				ended(implement11, "s1", "")),
			want: []autopilot.Status{
				status("login", autopilot.StatusRunning, waitsIn(implement11, "s1", "")),
				idle("search", busyWith("login")),
			},
			turns: []autopilot.Turn{{Step: implement11, Session: "s1", Running: true}},
		},
		{
			name: "a still-running turn of a Feature that left Now holds",
			in: snap([]tracker.Feature{feature("login", leftNow), feature("search")}, []session.Summary{sess("s1", session.Working)},
				ended(implement11, "s1", "")),
			want: []autopilot.Status{
				status("login", autopilot.StatusRunning, waitsIn(implement11, "s1", ""), func(s *autopilot.Status) { s.OutsideNow = true }),
				idle("search", busyWith("login")),
			},
			turns: []autopilot.Turn{{Step: implement11, Session: "s1", Running: true}},
		},
		{
			name: "an ended turn of a Feature that left Now doesn't hold",
			// The user moved login to Next with fh just now: for 7 days it
			// is no Roadmap candidate (#702).
			in: withCandidateEvents(snap([]tracker.Feature{feature("login", leftNow), feature("search")}, []session.Summary{sess("s1", session.Waiting)},
				ended(implement11, "s1", classify.Asking)), movedOutOfNow("login", t0)),
			want: []autopilot.Status{
				status("login", autopilot.StatusOff, func(s *autopilot.Status) { s.Reason = autopilot.ReasonNotInNow }),
				idle("search", nothingToStart),
			},
		},
		{
			name: "a Feature moved out of Now with fh less than 7 days ago is no Roadmap candidate",
			in: withCandidateEvents(snap(candidatesBoard(), nil),
				movedOutOfNow("next1", t0.Add(-autopilot.LeftNowWait+time.Minute)), movedOutOfNow("next0", t0.Add(-autopilot.LeftNowWait-time.Minute))),
			want: append([]autopilot.Status{idle("login", nothingToStart)}, offCandidates()...),
			candidates: []autopilot.Candidate{inNextCandidate("next0"),
				{Feature: "approved2", Ref: "#approved2", Title: "Approved 2", Why: "approved Spec with 2 ready Tickets"},
				{Feature: "approved1", Ref: "#approved1", Title: "Approved 1", Why: "approved Spec with 1 ready Ticket"}},
			record: true,
		},
		{
			name:       "a Feature moved out of Now with fh 7 days ago is a Roadmap candidate again",
			in:         withCandidateEvents(snap(candidatesBoard(), nil), movedOutOfNow("next1", t0.Add(-autopilot.LeftNowWait))),
			want:       append([]autopilot.Status{idle("login", nothingToStart)}, offCandidates()...),
			candidates: threeCandidates().Candidates,
			record:     true,
		},
		{
			name: "a Ticket missing from the board holds",
			in: snap([]tracker.Feature{feature("login"), feature("search")}, []session.Summary{sess("s1", session.Exited)},
				ended(implement99, "s1", "")),
			want: []autopilot.Status{
				status("login", autopilot.StatusWaiting, waitsIn(implement99, "s1", autopilot.ReasonExited)),
				idle("search", nothingToStart),
			},
			turns: []autopilot.Turn{{Step: implement99, Session: "s1", Reason: autopilot.ReasonExited}},
		},
		{
			name:  "an unreadable board holds",
			in:    snap(nil, []session.Summary{sess("s1", session.Exited)}, ended(implement11, "s1", "")),
			want:  []autopilot.Status{},
			turns: []autopilot.Turn{{Step: implement11, Session: "s1", Reason: autopilot.ReasonExited}},
		},
		{
			name: "a running turn shows on an unreadable board",
			in:   snap(nil, []session.Summary{sess("s1", session.Working)}, ended(implement11, "s1", "")),
			want: []autopilot.Status{
				status("login", autopilot.StatusRunning, waitsIn(implement11, "s1", "")),
			},
			turns: []autopilot.Turn{{Step: implement11, Session: "s1", Running: true}},
		},
		{
			name: "a turn that ended done doesn't hold",
			in: snap([]tracker.Feature{feature("login"), feature("search")}, []session.Summary{sess("s1", session.Waiting)},
				ended(implement11, "s1", classify.Done)),
			want: []autopilot.Status{idle("login", nothingToStart), idle("search", nothingToStart)},
		},
		{
			name: "a review that found problems doesn't hold: a Rework round follows",
			in: snap([]tracker.Feature{feature("login"), feature("search")}, []session.Summary{sess("s1", session.Waiting)},
				ended(review11, "s1", classify.Changes)),
			want: []autopilot.Status{idle("login", nothingToStart), idle("search", nothingToStart)},
		},
		{
			name: "a turn whose Session the user closed doesn't hold",
			in: snap([]tracker.Feature{feature("login"), feature("search")}, nil,
				ended(implement11, "s1", classify.Asking)),
			want: []autopilot.Status{idle("login", nothingToStart), idle("search", nothingToStart)},
		},
		{
			name: "a Stop point holds its Feature though another Feature's later turn ended done",
			in: snap([]tracker.Feature{feature("login"), feature("search")}, []session.Summary{sess("s1", session.Waiting), sess("s2", session.Waiting)},
				ended(searchImplement, "s2", classify.Asking), ended(implement11, "s1", classify.Done)),
			want: []autopilot.Status{
				idle("login", nothingToStart),
				status("search", autopilot.StatusWaiting, waitsIn(searchImplement, "s2", autopilot.ReasonAsking)),
			},
			turns: []autopilot.Turn{{Step: searchImplement, Session: "s2", Reason: autopilot.ReasonAsking}},
		},
		{
			// A second Reject or Request changes sends a new turn of the
			// same step into the same Session (revise): the reason is the
			// latest turn's, not the verdict of the one before.
			name: "the holder's reason is its latest turn's when an earlier turn of the same step ran in the same Session",
			in: snap([]tracker.Feature{feature("login")}, []session.Summary{sess("s1", session.Exited)},
				ended(implement11, "s1", classify.Asking), ended(implement11, "s1", "")),
			want: []autopilot.Status{
				status("login", autopilot.StatusWaiting, waitsIn(implement11, "s1", autopilot.ReasonExited)),
			},
			turns: []autopilot.Turn{{Step: implement11, Session: "s1", Reason: autopilot.ReasonExited}},
		},
		{
			name:  "a board that was read and lists no Feature doesn't hold an ended turn",
			in:    snap([]tracker.Feature{}, []session.Summary{sess("s1", session.Exited)}, ended(implement11, "s1", "")),
			want:  []autopilot.Status{},
			turns: nil,
		},
		{
			// Not shown until recorded: the runner records it only in a look
			// that starts no turn, so the status can't show it in the moment
			// between two turns.
			name:       "Roadmap candidates when nothing in Now is Startable: Features in Next, then approved Specs, at most 3",
			in:         snap(candidatesBoard(), nil),
			want:       append([]autopilot.Status{idle("login", nothingToStart)}, offCandidates()...),
			candidates: threeCandidates().Candidates,
			record:     true,
		},
		{
			// An implement turn ended done, and its Ticket waits for the
			// review the runner starts next: the list recorded before that
			// turn doesn't show in between, and isn't recorded again (#701:
			// only a new list is).
			name:   "an unchanged list after a work period is neither recorded again nor shown",
			in:     afterWork(withCandidateEvents(snap(withNow(feature("login")), []session.Summary{sess("s1", session.Idle)}), recorded("next1", "next0", "approved2"))),
			want:   append([]autopilot.Status{idle("login", nothingToStart)}, offCandidates()...),
			record: false,
		},
		{
			name:       "a list that changed after a work period is recorded",
			in:         afterWork(withCandidateEvents(snap(withNow(feature("login")), []session.Summary{sess("s1", session.Idle)}), recorded("next1", "next0"))),
			want:       append([]autopilot.Status{idle("login", nothingToStart)}, offCandidates()...),
			candidates: threeCandidates().Candidates,
			record:     true,
		},
		{
			name: "a list that changed after a work period shows once recorded",
			in: func() autopilot.Snapshot {
				s := afterWork(withCandidateEvents(snap(withNow(feature("login")), []session.Summary{sess("s1", session.Idle)}), recorded("next1", "next0")))
				e := recorded("next1", "next0", "approved2")
				e.Time = t0.Add(2 * time.Minute)
				s.History = append(s.History, e)
				return s
			}(),
			want: append(append([]autopilot.Status{idle("login", nothingToStart)}, offCandidates()...), threeCandidates()),
		},
		{
			// The board can't say when a Feature left Now: a move made
			// outside fh leaves no left-now event.
			name: "a Feature moved out of Now outside fh is a Roadmap candidate at once",
			in: snap([]tracker.Feature{feature("login", leftNow), feature("search")}, []session.Summary{sess("s1", session.Waiting)},
				ended(implement11, "s1", classify.Asking)),
			want: []autopilot.Status{
				status("login", autopilot.StatusOff, func(s *autopilot.Status) { s.Reason = autopilot.ReasonNotInNow }),
				idle("search", nothingToStart),
			},
			candidates: []autopilot.Candidate{inNextCandidate("login")},
			record:     true,
		},
		{
			name: "no Roadmap candidates when a Ticket in Now is Startable",
			in:   snap(withNow(feature("login", startable13BlockedTicket12)), nil),
			want: append([]autopilot.Status{idle("login", autopilot.Why{Reason: autopilot.ReasonBlocked, Ticket: "12", Blocker: "11"})},
				offCandidates()...),
		},
		{
			name: "no Roadmap candidates while a turn takes the turn slot",
			in:   snap(withNow(feature("login")), []session.Summary{sess("s1", session.Working)}, ended(implement11, "s1", "")),
			want: append([]autopilot.Status{status("login", autopilot.StatusRunning, waitsIn(implement11, "s1", ""))},
				offCandidates()...),
			turns: []autopilot.Turn{{Step: implement11, Session: "s1", Running: true}},
		},
		{
			name: "no Roadmap candidates with Autopilot off",
			in: func() autopilot.Snapshot {
				s := snap(withNow(feature("login")), nil)
				s.On = false
				return s
			}(),
			want: append([]autopilot.Status{status("login", autopilot.StatusOff, func(s *autopilot.Status) { s.Reason = autopilot.ReasonAutopilotOff })},
				offCandidates()...),
		},
		{
			name: "the same list is not recorded twice",
			in:   withCandidateEvents(snap(withNow(feature("login")), nil), recorded("next1", "next0", "approved2")),
			want: append(append([]autopilot.Status{idle("login", nothingToStart)}, offCandidates()...), threeCandidates()),
		},
		{
			name:   "a list that changed is recorded again",
			in:     withCandidateEvents(snap(withNow(feature("login")), nil), recorded("next1", "next0")),
			want:   append([]autopilot.Status{idle("login", nothingToStart)}, offCandidates()...),
			record: true,
		},
		{
			name: "a dismissed list stays away",
			in: withCandidateEvents(snap(withNow(feature("login")), nil),
				recorded("next1", "next0", "approved2"), dismissed("next1", "next0", "approved2")),
			want: append([]autopilot.Status{idle("login", nothingToStart)}, offCandidates()...),
		},
		{
			name: "a dismissed list comes back once the board changes it",
			in: withCandidateEvents(snap(withNow(feature("login")), nil),
				recorded("next1", "next0"), dismissed("next1", "next0")),
			want:   append([]autopilot.Status{idle("login", nothingToStart)}, offCandidates()...),
			record: true,
		},
		{
			// The board read before the move still lists next1 outside Now.
			name: "an Accept is no Dismiss: the list stays until the board changes it",
			in: withCandidateEvents(snap(withNow(feature("login")), nil),
				recorded("next1", "next0", "approved2"), accepted("next1")),
			want: append(append([]autopilot.Status{idle("login", nothingToStart)}, offCandidates()...), threeCandidates()),
		},
		{
			name: "the holder waits with its turn's Session though its latest event is about another Ticket (#675)",
			in: func() autopilot.Snapshot {
				f := feature("login")
				f.Tickets = append(f.Tickets, tracker.Ticket{Number: "12", Closed: true, Stage: tracker.StageShipped})
				s := snap([]tracker.Feature{f}, []session.Summary{sess("s1", session.Exited)}, ended(review11, "s1", ""))
				s.History = append(s.History, autopilot.Event{Step: step("login", "12", "code-review"),
					Kind: autopilot.KindStop, Time: t0, Session: "s2", Reason: autopilot.ReasonMerge})
				return s
			}(),
			want: []autopilot.Status{
				status("login", autopilot.StatusWaiting, waitsIn(review11, "s1", autopilot.ReasonExited)),
			},
			turns: []autopilot.Turn{{Step: review11, Session: "s1", Reason: autopilot.ReasonExited}},
		},
	} {
		t.Run(c.name, func(t *testing.T) {
			got := autopilot.Decide(c.in)
			if !reflect.DeepEqual(got.Statuses, c.want) {
				t.Errorf("Autopilot statuses\n%+v\nwant\n%+v", got.Statuses, c.want)
			}
			if !reflect.DeepEqual(got.FeatureTurns, c.turns) {
				t.Errorf("turns %+v, want %+v", got.FeatureTurns, c.turns)
			}
			if got.RecordCandidates != c.record {
				t.Errorf("record Roadmap candidates = %v, want %v", got.RecordCandidates, c.record)
			}
			if c.candidates != nil && !reflect.DeepEqual(got.Candidates, c.candidates) {
				t.Errorf("Roadmap candidates %+v, want %+v", got.Candidates, c.candidates)
			}
		})
	}
}

// exitedFirst is a turn whose Session exited before it ended.
func exitedFirst(s autopilot.Step, id string) func() (autopilot.Action, []autopilot.Event) {
	return func() (autopilot.Action, []autopilot.Event) {
		a, h := turn(s, id, "")
		a.Exited = true
		return a, h
	}
}

// With Autopilot off, a reopened Session is no running turn either.
func TestAReopenedSessionWithAutopilotOffIsNotRunning(t *testing.T) {
	in := snap([]tracker.Feature{feature("login")}, []session.Summary{sess("s1", session.Idle)}, exitedFirst(step("login", "11", "implement"), "s1"))
	in.On = false
	if st := autopilot.Decide(in).Statuses[0]; st.Kind != autopilot.StatusOff {
		t.Errorf("status %+v, want off", st)
	}
}

// Whole-Feature turns share the main tree on the local tracker: a Feature
// whose next step is one is busy with the Feature whose turn runs there,
// though a turn slot is free.
func TestAFeatureIsBusyWithTheTurnInTheMainTree(t *testing.T) {
	atSpec := func(f *tracker.Feature) { f.Stage, f.Tickets = tracker.StageSpec, nil }
	shipped := func(f *tracker.Feature) { f.Stage, f.Closed = tracker.StageShipped, true }
	implemented := ended(step("search", "11", "implement"), "old", classify.Done)
	for _, c := range []struct {
		name   string
		search tracker.Feature
		runs   autopilot.Step
		shared bool
		before []func() (autopilot.Action, []autopilot.Event)
		busy   bool
	}{
		{name: "to-tickets waits for to-tickets", search: feature("search", atSpec), runs: step("login", "", "to-tickets"), shared: true, busy: true},
		{name: "a retro waits for to-tickets", search: feature("search", shipped), runs: step("login", "", "to-tickets"), shared: true, busy: true,
			before: []func() (autopilot.Action, []autopilot.Event){implemented}},
		{name: "a retro that never comes waits for nothing", search: feature("search", shipped), runs: step("login", "", "to-tickets"), shared: true},
		{name: "a Ticket's turn runs in its own Worktree", search: feature("search", atSpec), runs: step("login", "11", "implement"), shared: true},
		{name: "on GitHub each Feature has its Worktree", search: feature("search", atSpec), runs: step("login", "", "to-tickets")},
		{name: "a Feature with Tickets needs no main tree", search: feature("search"), runs: step("login", "", "to-tickets"), shared: true},
	} {
		t.Run(c.name, func(t *testing.T) {
			in := snap([]tracker.Feature{feature("login"), c.search}, []session.Summary{sess("s1", session.Working)},
				append(c.before, ended(c.runs, "s1", ""))...)
			in.TurnLimit, in.SharedMainTree = 2, c.shared
			st := autopilot.Decide(in).Statuses[1]
			if got := reflect.DeepEqual(st.Why, busyWith("login")); st.Kind != autopilot.StatusIdle || got != c.busy {
				t.Errorf("search %+v, want idle, and busy with login: %v", st, c.busy)
			}
		})
	}
}

// The decision lists the turn of every Feature of the Project that runs or
// waits at a Stop point (#349). Only those that run take a turn slot, each
// of them, also past the TurnLimit (#351).
func TestTheTurnOfEachFeature(t *testing.T) {
	login, search := step("login", "11", "implement"), step("search", "11", "implement")
	loginRuns := autopilot.Turn{Step: login, Session: "s1", Running: true}
	searchRuns := autopilot.Turn{Step: search, Session: "s2", Running: true}
	searchAsks := autopilot.Turn{Step: search, Session: "s2", Reason: autopilot.ReasonAsking}
	onPermission := func(id string) session.Summary {
		s := sess(id, session.Waiting)
		s.Waiting = session.WaitingPermission
		return s
	}
	now := []tracker.Feature{feature("login"), feature("search")}
	for _, c := range []struct {
		name string
		in   autopilot.Snapshot
		// features is the turn of each Feature, newest first; slots is the
		// turn slots in use.
		features, slots []autopilot.Turn
	}{
		{
			name: "one runs, an older one of another Feature ended at a question",
			in: snap(now, []session.Summary{sess("s1", session.Working), sess("s2", session.Waiting)},
				ended(search, "s2", classify.Asking), ended(login, "s1", "")),
			features: []autopilot.Turn{loginRuns, searchAsks},
			slots:    []autopilot.Turn{loginRuns},
		},
		{
			name: "two run, the older one waiting on a permission request",
			in: snap(now, []session.Summary{sess("s1", session.Working), onPermission("s2")},
				ended(search, "s2", ""), ended(login, "s1", "")),
			features: []autopilot.Turn{loginRuns, searchRuns},
			slots:    []autopilot.Turn{loginRuns, searchRuns},
		},
		{
			name: "a Session that exited with no verdict runs no more: it holds its Feature",
			in: snap(now, []session.Summary{sess("s1", session.Working), sess("s2", session.Exited)},
				ended(search, "s2", ""), ended(login, "s1", "")),
			features: []autopilot.Turn{loginRuns, {Step: search, Session: "s2", Reason: autopilot.ReasonExited}},
			slots:    []autopilot.Turn{loginRuns},
		},
		{
			name: "a Session that exited mid-turn and was reopened runs none: it holds its Feature",
			in: snap(now, []session.Summary{sess("s1", session.Working), sess("s2", session.Idle)},
				exitedFirst(search, "s2"), ended(login, "s1", "")),
			features: []autopilot.Turn{loginRuns, {Step: search, Session: "s2", Reason: autopilot.ReasonExited}},
			slots:    []autopilot.Turn{loginRuns},
		},
		{
			name: "a Feature that left Now is not listed once its Session exited mid-turn, though it is open again",
			in: snap([]tracker.Feature{feature("login"), feature("search", leftNow)},
				[]session.Summary{sess("s1", session.Working), sess("s2", session.Idle)},
				exitedFirst(search, "s2"), ended(login, "s1", "")),
			features: []autopilot.Turn{loginRuns},
			slots:    []autopilot.Turn{loginRuns},
		},
		{
			name: "a Feature that left Now is listed while its turn runs",
			in: snap([]tracker.Feature{feature("login"), feature("search", leftNow)},
				[]session.Summary{sess("s1", session.Working), sess("s2", session.Working)},
				ended(search, "s2", ""), ended(login, "s1", "")),
			features: []autopilot.Turn{loginRuns, searchRuns},
			slots:    []autopilot.Turn{loginRuns, searchRuns},
		},
		{
			name: "a Feature that left Now is not listed once its turn ended",
			in: snap([]tracker.Feature{feature("login"), feature("search", leftNow)},
				[]session.Summary{sess("s1", session.Working), sess("s2", session.Waiting)},
				ended(search, "s2", classify.Asking), ended(login, "s1", "")),
			features: []autopilot.Turn{loginRuns},
			slots:    []autopilot.Turn{loginRuns},
		},
		{
			// The user's Session is on search's Ticket and works, as an
			// Autopilot turn's would.
			name: "a Session the user started by hand is not listed",
			in: snap(now, []session.Summary{sess("s1", session.Working),
				{ID: "mine", Project: proj, State: session.Working, Link: &tracker.Link{Feature: "search", Ticket: "11"}}},
				ended(login, "s1", "")),
			features: []autopilot.Turn{loginRuns},
			slots:    []autopilot.Turn{loginRuns},
		},
		{
			name: "a Feature is listed once, by its latest turn",
			in: snap(now, []session.Summary{sess("s1", session.Working), sess("s2", session.Waiting), sess("s3", session.Waiting)},
				ended(step("search", "12", "implement"), "s3", classify.Stuck), ended(search, "s2", classify.Asking), ended(login, "s1", "")),
			features: []autopilot.Turn{loginRuns, searchAsks},
			slots:    []autopilot.Turn{loginRuns},
		},
		{
			name: "a turn that waits at a question takes no turn slot",
			in: snap(now, []session.Summary{sess("s1", session.Waiting), sess("s2", session.Waiting)},
				ended(login, "s1", classify.Done), ended(search, "s2", classify.Asking)),
			features: []autopilot.Turn{searchAsks},
		},
		{
			name: "an older turn that runs takes a turn slot though a newer one ended done",
			in: snap(now, []session.Summary{sess("s1", session.Waiting), sess("s2", session.Working)},
				ended(search, "s2", ""), ended(login, "s1", classify.Done)),
			features: []autopilot.Turn{searchRuns},
			slots:    []autopilot.Turn{searchRuns},
		},
	} {
		t.Run(c.name, func(t *testing.T) {
			got := autopilot.Decide(c.in)
			if !reflect.DeepEqual(got.FeatureTurns, c.features) {
				t.Errorf("turns of the Features %+v, want %+v", got.FeatureTurns, c.features)
			}
			if !reflect.DeepEqual(got.Turns, c.slots) {
				t.Errorf("turn slots in use %+v, want %+v", got.Turns, c.slots)
			}
		})
	}
}

// The Roadmap candidates (#702): when nothing in Now is Startable and no
// turn takes the turn slot, the decision lists up to 3 Features to move to
// Now, from the board, and says whether the runner records that list.

// offBoard is the Features outside Now the candidates rows read, in board
// order: two in Next (next1 with a ready Ticket, next0 with none), two
// approved Specs with ready Tickets (approved2 in Later, approved1 with no
// group), an unapproved one, and a closed one in Next.
func offBoard() []tracker.Feature {
	ready := func(n string) tracker.Ticket {
		return tracker.Ticket{Number: n, Stage: tracker.StageTickets, Label: tracker.ReadyLabel}
	}
	return []tracker.Feature{
		{ID: "next1", Ref: "#next1", Title: "Next 1", Stage: tracker.StageTickets, Roadmap: "next", Tickets: []tracker.Ticket{ready("21")}},
		{ID: "approved2", Ref: "#approved2", Title: "Approved 2", Stage: tracker.StageTickets, Roadmap: "later", Approved: true,
			Tickets: []tracker.Ticket{ready("31"), ready("32"), {Number: "33", Closed: true, Label: tracker.ReadyLabel}}},
		{ID: "approved1", Ref: "#approved1", Title: "Approved 1", Stage: tracker.StageTickets, Approved: true, Tickets: []tracker.Ticket{ready("41")}},
		{ID: "unapproved", Stage: tracker.StageTickets, Roadmap: "later", Tickets: []tracker.Ticket{ready("51")}},
		{ID: "closed", Closed: true, Stage: tracker.StageShipped, Roadmap: "next"},
		{ID: "next0", Stage: tracker.StageSpec, Roadmap: "next"},
	}
}

// withNow is the board with now, in Now, before offBoard.
func withNow(now tracker.Feature) []tracker.Feature {
	return append([]tracker.Feature{now}, offBoard()...)
}

func candidatesBoard() []tracker.Feature { return withNow(feature("login")) }

func notInNow(s *autopilot.Status) { s.Reason = autopilot.ReasonNotInNow }

// offCandidates are the Autopilot statuses of offBoard's Features.
func offCandidates() []autopilot.Status {
	var out []autopilot.Status
	for _, f := range offBoard() {
		out = append(out, status(f.ID, autopilot.StatusOff, notInNow))
	}
	return out
}

// roadmapCandidates is the Project's Roadmap candidates Stop point.
func roadmapCandidates(list ...autopilot.Candidate) autopilot.Status {
	return autopilot.Status{Project: proj, Kind: autopilot.StatusWaiting, Reason: autopilot.ReasonRoadmapCandidates, Candidates: list}
}

func inNextCandidate(id string) autopilot.Candidate {
	return autopilot.Candidate{Feature: id, Why: "in Next"}
}

// threeCandidates is the Stop point offBoard gives.
func threeCandidates() autopilot.Status {
	return roadmapCandidates(
		autopilot.Candidate{Feature: "next1", Ref: "#next1", Title: "Next 1", Why: "in Next, 1 ready Ticket"},
		inNextCandidate("next0"),
		autopilot.Candidate{Feature: "approved2", Ref: "#approved2", Title: "Approved 2", Why: "approved Spec with 2 ready Tickets"},
	)
}

func withCandidateEvents(s autopilot.Snapshot, events ...autopilot.Event) autopilot.Snapshot {
	s.History = append(s.History, events...)
	return s
}

// candidatesEvent is a Project's event about its Roadmap candidates.
func candidatesEvent(kind autopilot.EventKind, answer string, ids ...string) autopilot.Event {
	return autopilot.Event{Step: autopilot.Step{Project: proj}, Kind: kind, Time: t0,
		Reason: autopilot.ReasonRoadmapCandidates, Answer: answer, Candidates: ids}
}

func recorded(ids ...string) autopilot.Event { return candidatesEvent(autopilot.KindStop, "", ids...) }
func dismissed(ids ...string) autopilot.Event {
	return candidatesEvent(autopilot.KindUser, autopilot.AnswerDismiss, ids...)
}
func accepted(id string) autopilot.Event {
	return candidatesEvent(autopilot.KindUser, autopilot.AnswerAccept, id)
}

// afterWork adds to s an implement turn of login's Ticket 11 that ended
// done a minute after t0, after the candidates events of t0: a work period.
func afterWork(s autopilot.Snapshot) autopilot.Snapshot {
	a, h := turn(step("login", "11", "implement"), "s1", classify.Done)
	a.Time = t0.Add(time.Minute)
	for i := range h {
		h[i].Time = t0.Add(time.Minute)
	}
	s.Actions, s.History = append(s.Actions, a), append(s.History, h...)
	return s
}

// movedOutOfNow is the user's move of Feature id out of Now with fh, at at.
func movedOutOfNow(id string, at time.Time) autopilot.Event {
	return autopilot.Event{Step: autopilot.Step{Project: proj}, Kind: autopilot.KindUser, Time: at,
		Answer: autopilot.AnswerLeftNow, Candidates: []string{id}}
}
