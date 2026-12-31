package status_test

import (
	"testing"

	"github.com/philipsahli/fullharness/internal/autopilot"
	"github.com/philipsahli/fullharness/internal/autopilot/status"
	"github.com/philipsahli/fullharness/internal/tracker"
)

// Machine busy (#354, ADR 0020): the Autopilot turns of all Projects reach
// the cap in config.toml, so a Feature waits though its own Project has a
// turn free. MachineTurns counts this Project's turns too.

var machineBusy = status.Why{Reason: status.MachineBusy}

func TestMachineBusyWhenTheCapIsReached(t *testing.T) {
	for _, c := range []struct {
		name          string
		searchRuns    bool // search's turn runs in this Project
		limit         int  // the Project's turns at once
		machine, most int
		want          []status.Why
	}{
		{"only the cap is reached, by other Projects", false, 2, 3, 3, []status.Why{machineBusy}},
		{"only the cap is reached, with a turn of this Project", true, 2, 3, 3, []status.Why{machineBusy}},
		{"more turns than the cap, after a restart with a lower one", false, 2, 4, 3, []status.Why{machineBusy}},
		{"both limits: Project busy comes first", true, 1, 3, 3, []status.Why{busyWithSearch, machineBusy}},
		{"only the Project's limit", true, 1, 2, 3, []status.Why{busyWithSearch}},
		{"neither", true, 2, 2, 3, []status.Why{nothingToStart}},
		{"no cap", false, 2, 9, 0, []status.Why{nothingToStart}},
	} {
		t.Run(c.name, func(t *testing.T) {
			in := status.Input{On: true, TurnLimit: c.limit, MachineTurns: c.machine, MaxTurns: c.most,
				Features: []tracker.Feature{feature("login"), feature("search")}}
			if c.searchRuns {
				searchHolds(&in)
			}
			check(t, statusOf(t, "login", in), idle(c.want...))
		})
	}
}

// Machine busy sits right after Project busy: before a blocked Ticket when
// a Ticket is Startable, after the branches with no Session when none is.
func TestMachineBusyFollowsProjectBusyInTheOrder(t *testing.T) {
	startable13 := func(f *tracker.Feature) {
		f.Tickets = append(f.Tickets, tracker.Ticket{Number: "13", Stage: tracker.StageTickets, Label: tracker.ReadyLabel, Startable: true})
	}
	for _, c := range []struct {
		name string
		mod  []func(*tracker.Feature)
		want []status.Why
	}{
		{"a Startable Ticket", []func(*tracker.Feature){prOpenedByHand, ticket12BlockedBy11, startable13},
			[]status.Why{mergeWaits, busyWithSearch, machineBusy, blockedBy11, noSession11}},
		{"no Startable Ticket", []func(*tracker.Feature){prOpenedByHand, ticket12BlockedBy11},
			[]status.Why{mergeWaits, blockedBy11, noSession11, busyWithSearch, machineBusy}},
	} {
		t.Run(c.name, func(t *testing.T) {
			in := status.Input{On: true, MachineTurns: 1, MaxTurns: 1,
				Features:  []tracker.Feature{feature("login", c.mod...), feature("search")},
				NoSession: []autopilot.NoSession{branchWithNoSession("login", "11", false)}}
			searchHolds(&in)
			check(t, statusOf(t, "login", in), idle(c.want...))
		})
	}
}

// As with Project busy, a Feature isn't busy with its own turn: the one
// turn on the machine is login's, whose latest event is the user's answer
// at another Ticket's Stop point.
func TestMachineBusyIsNeverAboutTheFeaturesOwnTurn(t *testing.T) {
	in := status.Input{On: true, TurnLimit: 2, MachineTurns: 1, MaxTurns: 1, Features: []tracker.Feature{feature("login"), feature("search")}}
	runs("login")(&in)
	if got := statusOf(t, "search", in); got.Kind != status.Idle || got.Reason != status.MachineBusy {
		t.Errorf("search %+v, want idle, Machine busy", got)
	}

	answer := skill("login", "12", "code-review", "", t1)
	answer.Kind, answer.Answer = autopilot.KindUser, autopilot.AnswerLooksGood
	in.History = append(in.History, answer)
	check(t, statusOf(t, "login", in), idle(nothingToStart))
}

func TestMachineBusyIsOnlyAnIdleReason(t *testing.T) {
	in := status.Input{On: true, MachineTurns: 1, MaxTurns: 1, Features: []tracker.Feature{feature("login", atSpec(false))}}
	if got := statusOf(t, "login", in); got.Kind != status.Waiting || got.Reasons != nil {
		t.Errorf("got %+v, want waiting at Approve spec with no idle reasons", got)
	}
}
