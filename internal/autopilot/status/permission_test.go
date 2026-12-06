package status_test

import (
	"testing"

	"github.com/philipsahli/fullharness/internal/autopilot"
	"github.com/philipsahli/fullharness/internal/autopilot/status"
	"github.com/philipsahli/fullharness/internal/classify"
	"github.com/philipsahli/fullharness/internal/session"
	"github.com/philipsahli/fullharness/internal/tracker"
)

// A permission request is a Stop point while the turn still runs
// (GLOSSARY.md, Stop point; #561): from the moment the Session is Waiting
// on it until the user answers, the Autopilot status is waiting, not
// running. In its own file, apart from status_test.go, so #560's change to
// that file rebases without a conflict.

// asking is Session id Waiting on a permission request, in its turn.
func asking(id string) session.Summary {
	s := sess(id, session.Waiting)
	s.Waiting = session.WaitingPermission
	s.Tool = "Edit internal/app/merge_test.go"
	return s
}

// request is an open permission request of Session id in the Inbox.
func request(id, sid, title string) session.InboxItem {
	return session.InboxItem{Type: session.InboxPermission,
		Request: &session.Request{ID: id, Session: sid, Project: proj, Title: title, Status: session.StatusPending}}
}

func TestWaitingOnPermissionWhileTheTurnsSessionAsks(t *testing.T) {
	in := status.Input{On: true,
		Features: []tracker.Feature{feature("login")},
		History:  []autopilot.Event{skill("login", "11", "implement", "s1", t0)},
		Sessions: []session.Summary{asking("s1")},
		Inbox: []session.InboxItem{
			request("r0", "s2", "rm -rf build"), // another Session's request
			request("r1", "s1", "Edit internal/app/merge_test.go"),
			request("r2", "s1", "go test ./..."), // asked after r1: the Inbox lists it later
		},
	}
	check(t, statusOf(t, "login", in), want(status.Waiting, func(s *status.Status) {
		s.Skill, s.Ticket, s.Session = "implement", "11", "s1"
		s.Reason, s.Tool, s.Request = status.Permission, "Edit internal/app/merge_test.go", "r1"
	}))

	// The user answers: the turn runs on.
	in.Sessions = []session.Summary{sess("s1", session.Working)}
	in.Sessions[0].Tool = "Edit internal/app/merge_test.go"
	in.Inbox = in.Inbox[:1]
	check(t, statusOf(t, "login", in), want(status.Running, func(s *status.Status) {
		s.Skill, s.Ticket, s.Session, s.Tool = "implement", "11", "s1", "Edit internal/app/merge_test.go"
	}))
}

// The Session says it waits on a permission before the Inbox lists the
// request: still waiting, without the tool and the link.
func TestWaitingOnPermissionBeforeTheInboxListsIt(t *testing.T) {
	got := statusOf(t, "login", status.Input{On: true,
		Features: []tracker.Feature{feature("login")},
		History:  []autopilot.Event{skill("login", "11", "implement", "s1", t0)},
		Sessions: []session.Summary{asking("s1")},
	})
	check(t, got, want(status.Waiting, func(s *status.Status) {
		s.Skill, s.Ticket, s.Session, s.Reason = "implement", "11", "s1", status.Permission
	}))
}

// Waiting on a permission is still a turn that runs (ADR-0013): it shows
// with Autopilot off, outside Now, and when the tracker can't be read.
func TestWaitingOnPermissionOutsideNowAndWithoutTheTracker(t *testing.T) {
	in := status.Input{On: false,
		Features: []tracker.Feature{feature("login", inGroup("later"))},
		History:  []autopilot.Event{skill("login", "11", "implement", "s1", t0)},
		Sessions: []session.Summary{asking("s1")},
		Inbox:    []session.InboxItem{request("r1", "s1", "Edit internal/app/merge_test.go")},
	}
	check(t, statusOf(t, "login", in), want(status.Waiting, func(s *status.Status) {
		s.Skill, s.Ticket, s.Session, s.OutsideNow = "implement", "11", "s1", true
		s.Reason, s.Tool, s.Request = status.Permission, "Edit internal/app/merge_test.go", "r1"
	}))

	in.Features = nil
	got := status.Of(status.Input{Project: proj, History: in.History, Sessions: in.Sessions, Inbox: in.Inbox})
	if len(got) != 1 || got[0].Kind != status.Waiting || got[0].Reason != status.Permission {
		t.Errorf("got %+v, want login waiting on the permission", got)
	}
}

// A Session that is Waiting because its turn ended is not asking for a
// permission: the Autopilot status is what it was before #561. Before the
// turn end is classified the turn still counts as running; after, the
// recorded Stop point says why it waits.
func TestASessionWaitingAfterItsTurnEndedIsNotAPermissionWait(t *testing.T) {
	s := skill("login", "11", "implement", "s1", t0)
	ended := sess("s1", session.Waiting)
	ended.Waiting = session.WaitingTurn

	before := statusOf(t, "login", status.Input{On: true,
		Features: []tracker.Feature{feature("login")},
		History:  []autopilot.Event{s},
		Sessions: []session.Summary{ended},
	})
	check(t, before, want(status.Running, func(s *status.Status) {
		s.Skill, s.Ticket, s.Session = "implement", "11", "s1"
	}))

	after := statusOf(t, "login", status.Input{On: true,
		Features: []tracker.Feature{feature("login")},
		History:  []autopilot.Event{s, classified(s, classify.Asking, t1), stop(s, string(classify.Asking), t1)},
		Sessions: []session.Summary{ended},
	})
	check(t, after, want(status.Waiting, func(s *status.Status) {
		s.Skill, s.Ticket, s.Session, s.Reason = "implement", "11", "s1", status.Asking
	}))
}
