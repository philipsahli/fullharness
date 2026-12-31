package status_test

import (
	"testing"

	"github.com/philipsahli/fullharness/internal/autopilot"
	"github.com/philipsahli/fullharness/internal/autopilot/status"
	"github.com/philipsahli/fullharness/internal/session"
	"github.com/philipsahli/fullharness/internal/tracker"
)

// A wait keeps its start (#710): fh keeps when each wait for the user
// began, keyed by WaitOf, so "waited 3h" survives a status change that
// doesn't end the wait, and a restart (internal/app keeps the starts in
// state.json).

// waitingAt is login's waiting status at a Stop point with reason r, on
// Ticket ticket ("" for a step on the whole Feature).
func waitingAt(r status.Reason, ticket string, mod ...func(*status.Status)) status.Status {
	return want(status.Waiting, append([]func(*status.Status){func(s *status.Status) {
		s.Skill, s.Ticket, s.Reason = "implement", ticket, r
	}}, mod...)...)
}

func TestTheSameWaitThroughAChangeThatDoesntEndIt(t *testing.T) {
	mergeWaits11 := status.Why{Reason: status.MergeWaits, Ticket: "11", PR: 5}
	for name, pair := range map[string][2]status.Status{
		// The turn's Session exits while it waits for the answer.
		"asking, then exited": {
			waitingAt(status.Asking, "11", func(s *status.Status) { s.Session = "s1" }),
			waitingAt(status.Exited, "11", func(s *status.Status) { s.Session = "s1" }),
		},
		"stuck, then unsure": {waitingAt(status.Stuck, "11"), waitingAt(status.Unsure, "11")},
		// The idle reason text: another reason applies after the first.
		"merge waits, then one more idle reason": {
			idle(mergeWaits11),
			idle(mergeWaits11, status.Why{Reason: status.Blocked, Ticket: "12", Blocker: "11"}),
		},
		// Autopilot records the Stop point at the PR it saw waiting.
		"merge waits, then the Merge PR Stop point": {
			idle(mergeWaits11),
			waitingAt(status.Merge, "11", func(s *status.Status) { s.Skill = "code-review" }),
		},
		// The Project's own Stop point (#702): the user still hasn't moved
		// anything to Now while the board changes the list.
		"Roadmap candidates, then another list": {
			{Project: "/repo", Kind: status.Waiting, Reason: status.RoadmapCandidates,
				Candidates: []autopilot.Candidate{{Feature: "search", Why: "in Next"}}},
			{Project: "/repo", Kind: status.Waiting, Reason: status.RoadmapCandidates,
				Candidates: []autopilot.Candidate{{Feature: "search", Why: "in Next"}, {Feature: "export", Why: "in Next"}}},
		},
		"a new skill name at Approve spec": {
			waitingAt(status.SpecApproval, ""),
			waitingAt(status.SpecApproval, "", func(s *status.Status) { s.Skill = "to-tickets" }),
		},
	} {
		t.Run(name, func(t *testing.T) {
			a, okA := status.WaitOf(pair[0])
			b, okB := status.WaitOf(pair[1])
			if !okA || !okB || a != b {
				t.Errorf("waits %+v (%v) and %+v (%v), want one wait", a, okA, b, okB)
			}
		})
	}
}

func TestADifferentWait(t *testing.T) {
	for name, pair := range map[string][2]status.Status{
		"another Ticket":     {waitingAt(status.Asking, "11"), waitingAt(status.Asking, "12")},
		"another Stop point": {waitingAt(status.Asking, "11"), waitingAt(status.Screenshot, "11")},
		"another PR's Ticket": {
			idle(status.Why{Reason: status.MergeWaits, Ticket: "11", PR: 5}),
			idle(status.Why{Reason: status.MergeWaits, Ticket: "12", PR: 6}),
		},
		"Approve spec, then a turn's question": {waitingAt(status.SpecApproval, ""), waitingAt(status.Asking, "")},
		"another Feature": {
			waitingAt(status.Asking, "11"),
			waitingAt(status.Asking, "11", func(s *status.Status) { s.Feature = "search" }),
		},
		"another Project": {
			waitingAt(status.Asking, "11"),
			waitingAt(status.Asking, "11", func(s *status.Status) { s.Project = "/other" }),
		},
	} {
		t.Run(name, func(t *testing.T) {
			a, okA := status.WaitOf(pair[0])
			b, okB := status.WaitOf(pair[1])
			if !okA || !okB || a == b {
				t.Errorf("waits %+v (%v) and %+v (%v), want two waits", a, okA, b, okB)
			}
		})
	}
}

// Only a status that waits for the user names a wait. A permission wait
// keeps the start of its request (TestAPermissionWaitStartsWithItsRequest).
func TestNoWaitForAStatusThatWaitsForNothing(t *testing.T) {
	for name, s := range map[string]status.Status{
		"running":         want(status.Running, func(s *status.Status) { s.Skill, s.Ticket, s.Session = "implement", "11", "s1" }),
		"idle, blocked":   idle(status.Why{Reason: status.Blocked, Ticket: "12", Blocker: "11"}),
		"idle, busy":      idle(status.Why{Reason: status.ProjectBusy, Features: []string{"search"}}),
		"idle, machine":   idle(status.Why{Reason: status.MachineBusy}),
		"off":             want(status.Off, func(s *status.Status) { s.Reason = status.AutopilotOff }),
		"failed":          want(status.Failed, func(s *status.Status) { s.Skill, s.Error = "implement", "no Agent" }),
		"done":            want(status.Done),
		"on a permission": waitingAt(status.Permission, "11", func(s *status.Status) { s.Session, s.Request = "s1", "r1" }),
	} {
		if w, ok := status.WaitOf(s); ok {
			t.Errorf("%s: wait %+v, want none", name, w)
		}
	}
}

func TestAPermissionWaitStartsWithItsRequest(t *testing.T) {
	r := request("r1", "s1", "Edit internal/app/merge_test.go")
	r.CreatedAt = t1
	got := statusOf(t, "login", status.Input{On: true,
		Features: []tracker.Feature{feature("login")},
		History:  []autopilot.Event{skill("login", "11", "implement", "s1", t0)},
		Sessions: []session.Summary{asking("s1")},
		Inbox:    []session.InboxItem{r},
	})
	if got.Reason != status.Permission || !got.WaitingSince.Equal(t1) {
		t.Errorf("status %+v, want a permission wait since %v", got, t1)
	}
}
