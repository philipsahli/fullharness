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
	s := autopilot.Snapshot{Project: proj, On: true, TurnLimit: 1, Board: board, NoBoard: board == nil, Sessions: sessions}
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
		// want is the Autopilot statuses, in board order; turns the turn
		// slots in use.
		want  []autopilot.Status
		turns []autopilot.Turn
	}{
		{
			name: "the holder waits with its Session and reason: asking",
			in: snap([]tracker.Feature{feature("login"), feature("search")}, []session.Summary{sess("s1", session.Waiting)},
				ended(implement11, "s1", classify.Asking)),
			want: []autopilot.Status{
				status("login", autopilot.StatusWaiting, waitsIn(implement11, "s1", autopilot.ReasonAsking)),
				idle("search", busyWith("login")),
			},
			turns: []autopilot.Turn{{Step: implement11, Session: "s1", Reason: autopilot.ReasonAsking}},
		},
		{
			name: "the holder waits with its Session and reason: exited",
			in: snap([]tracker.Feature{feature("login"), feature("search")}, []session.Summary{sess("s1", session.Exited)},
				ended(implement11, "s1", "")),
			want: []autopilot.Status{
				status("login", autopilot.StatusWaiting, waitsIn(implement11, "s1", autopilot.ReasonExited)),
				idle("search", busyWith("login")),
			},
			turns: []autopilot.Turn{{Step: implement11, Session: "s1", Reason: autopilot.ReasonExited}},
		},
		{
			name: "project-busy comes before blocked when a Ticket is Startable",
			in: snap([]tracker.Feature{feature("login"), feature("search", startable13BlockedTicket12)}, []session.Summary{sess("s1", session.Waiting)},
				ended(implement11, "s1", classify.Asking)),
			want: []autopilot.Status{
				status("login", autopilot.StatusWaiting, waitsIn(implement11, "s1", autopilot.ReasonAsking)),
				idle("search", busyWith("login"), autopilot.Why{Reason: autopilot.ReasonBlocked, Ticket: "12", Blocker: "11"}),
			},
			turns: []autopilot.Turn{{Step: implement11, Session: "s1", Reason: autopilot.ReasonAsking}},
		},
		{
			name: "blocked comes before project-busy when no Ticket is Startable",
			in: snap([]tracker.Feature{feature("login"), feature("search", func(f *tracker.Feature) {
				startable13BlockedTicket12(f)
				f.Tickets = f.Tickets[:2]
			})}, []session.Summary{sess("s1", session.Waiting)},
				ended(implement11, "s1", classify.Asking)),
			want: []autopilot.Status{
				status("login", autopilot.StatusWaiting, waitsIn(implement11, "s1", autopilot.ReasonAsking)),
				idle("search", autopilot.Why{Reason: autopilot.ReasonBlocked, Ticket: "12", Blocker: "11"}, busyWith("login")),
			},
			turns: []autopilot.Turn{{Step: implement11, Session: "s1", Reason: autopilot.ReasonAsking}},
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
			in: snap([]tracker.Feature{feature("login", leftNow), feature("search")}, []session.Summary{sess("s1", session.Waiting)},
				ended(implement11, "s1", classify.Asking)),
			want: []autopilot.Status{
				status("login", autopilot.StatusOff, func(s *autopilot.Status) { s.Reason = autopilot.ReasonNotInNow }),
				idle("search", nothingToStart),
			},
		},
		{
			name: "a Ticket missing from the board holds",
			in: snap([]tracker.Feature{feature("login"), feature("search")}, []session.Summary{sess("s1", session.Exited)},
				ended(implement99, "s1", "")),
			want: []autopilot.Status{
				status("login", autopilot.StatusWaiting, waitsIn(implement99, "s1", autopilot.ReasonExited)),
				idle("search", busyWith("login")),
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
			name: "with a turn limit of 1 only the Project's latest Action holds",
			in: snap([]tracker.Feature{feature("login"), feature("search")}, []session.Summary{sess("s1", session.Waiting), sess("s2", session.Waiting)},
				ended(searchImplement, "s2", classify.Asking), ended(implement11, "s1", classify.Done)),
			want: []autopilot.Status{
				idle("login", nothingToStart),
				// Search's own latest event is its Stop point, whose Session
				// is still open: it waits there, without holding the Project.
				status("search", autopilot.StatusWaiting, waitsIn(searchImplement, "s2", autopilot.ReasonAsking)),
			},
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
			if !reflect.DeepEqual(got.Turns, c.turns) {
				t.Errorf("turns %+v, want %+v", got.Turns, c.turns)
			}
		})
	}
}
