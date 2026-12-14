// Package status works out each Feature's Autopilot status (GLOSSARY.md,
// ADR-0013): the Autopilot decision (autopilot.Decide, ADR 0030) on a fresh
// snapshot, with the live layer on top, the running tool call and an open
// permission request. It is pure logic with no I/O: internal/app reads the
// inputs and sends the result to the UI, which only draws it.
package status

import (
	"reflect"
	"time"

	"github.com/philipsahli/fullharness/internal/autopilot"
	"github.com/philipsahli/fullharness/internal/session"
	"github.com/philipsahli/fullharness/internal/tracker"
)

// The Autopilot status types live with the decision, which the runner
// reads too (#682); these names are the ones the rest of fh uses.
type (
	Kind   = autopilot.StatusKind
	Reason = autopilot.Reason
	Why    = autopilot.Why
	Status = autopilot.Status
)

const (
	Off     = autopilot.StatusOff
	Idle    = autopilot.StatusIdle
	Running = autopilot.StatusRunning
	Waiting = autopilot.StatusWaiting
	Failed  = autopilot.StatusFailed
	Done    = autopilot.StatusDone
)

const (
	SpecApproval Reason = autopilot.ReasonSpecApproval // Approve spec
	Merge        Reason = autopilot.ReasonMerge
	Screenshot   Reason = autopilot.ReasonScreenshot // Screenshot review
	Exited       Reason = autopilot.ReasonExited     // the Session exited before its turn ended
	Rework       Reason = autopilot.ReasonRework     // Stuck after rework (#113)
	Conflicts    Reason = autopilot.ReasonConflicts  // a PR still conflicts with main after Autopilot's rebase turns
	// RoadmapCandidates: the Project's own Stop point, with no Feature
	// (#702). It is a wait class of its own: it is no turn's wait and no
	// PR's, and a list the board changes is still the same wait.
	RoadmapCandidates Reason = autopilot.ReasonRoadmapCandidates
	Asking                   = autopilot.ReasonAsking
	Stuck                    = autopilot.ReasonStuck
	Unsure                   = autopilot.ReasonUnsure
	Changes                  = autopilot.ReasonChanges
	CloseSpec                = autopilot.ReasonCloseSpec
	AutopilotOff             = autopilot.ReasonAutopilotOff
	NotInNow                 = autopilot.ReasonNotInNow
	Updating                 = autopilot.ReasonUpdating
	MergeWaits               = autopilot.ReasonMergeWaits
	Blocked                  = autopilot.ReasonBlocked
	NoSession         Reason = autopilot.ReasonNoSession
	AgentWorktree            = autopilot.ReasonAgentWorktree
	ProjectBusy              = autopilot.ReasonProjectBusy
	NothingToStart           = autopilot.ReasonNothingToStart
	AllTicketsClosed         = autopilot.ReasonAllTicketsClosed
	Permission               = autopilot.ReasonPermission
	// TriageProposal: the Project's own Stop point at the end of a triage
	// turn, with no Feature and the issue as its Ticket (#703).
	TriageProposal Reason = autopilot.ReasonTriageProposal
)

// Names lists every reason's name as the user reads it, for the UI
// (autopilot.ReasonNames).
func Names() map[Reason]string { return autopilot.ReasonNames() }

// Input is what one Project's Autopilot statuses are worked out from.
type Input struct {
	Project string
	On      bool // the Project's Autopilot switch
	// Features is the Project's board with Stages derived. NoBoard: the
	// tracker can't be read (an empty board is one that was read).
	Features []tracker.Feature
	NoBoard  bool
	// History and Actions are Autopilot's record, oldest first; entries of
	// other Projects are skipped.
	History  []autopilot.Event
	Actions  []autopilot.Action
	Sessions []session.Summary
	// Inbox is the open Inbox items, oldest first: a permission wait names
	// its Session's oldest request.
	Inbox []session.InboxItem
	// Updating: fh is updating and restarts in a moment, so Autopilot
	// starts no turn; an idle Feature says so.
	Updating bool
	// NoSession is the Branches with no Session of the Features in Now,
	// from the check the runner makes before it resumes one
	// (autopilot.Runner.NoSessions), so the two can't disagree.
	NoSession []autopilot.NoSession
	// TurnLimit is the Project's Autopilot turns at once
	// (autopilot.Snapshot.TurnLimit).
	TurnLimit int
}

// Of returns the Autopilot status of each Feature in in.Features, in their
// order, then of each other Feature in the history whose turn still runs:
// a running turn shows even when the tracker can't be read. Since is left
// zero for Stamp.
func Of(in Input) []Status {
	d := autopilot.Decide(autopilot.Snapshot{Project: in.Project, On: in.On,
		Board: in.Features, NoBoard: in.NoBoard, Actions: in.Actions, History: in.History,
		Sessions: in.Sessions, Updating: in.Updating, NoSession: in.NoSession, TurnLimit: in.TurnLimit})
	sessions := map[string]session.Summary{}
	for _, s := range in.Sessions {
		sessions[s.ID] = s
	}
	out := d.Statuses
	for i := range out {
		live(&out[i], sessions, in.Inbox)
	}
	return out
}

// live adds the live layer to a running turn's status st: the tool call
// its Session is on, or the permission request it waits on.
func live(st *Status, sessions map[string]session.Summary, inbox []session.InboxItem) {
	s, ok := sessions[st.Session]
	if st.Kind != Running || !ok {
		return
	}
	st.Tool = s.Tool
	if s.Waiting == session.WaitingPermission {
		// A Stop point while the turn runs (GLOSSARY.md): it waits for the
		// user, named by the request the Inbox lists first.
		st.Kind, st.Reason, st.Tool = Waiting, Permission, ""
		if r := oldestRequest(inbox, s.ID); r != nil {
			// The request is the wait, so it began when the Agent asked.
			st.Tool, st.Request, st.WaitingSince = r.Title, r.ID, r.CreatedAt
		}
	}
}

// oldestRequest is Session id's first open permission request in inbox,
// which lists the oldest first; nil when it has none yet.
func oldestRequest(inbox []session.InboxItem, id string) *session.Request {
	for _, it := range inbox {
		if it.Type == session.InboxPermission && it.Request != nil && it.Session == id {
			return it.Request
		}
	}
	return nil
}

// Wait is one wait for the user that an Autopilot status names (#710). Two
// statuses name the same wait when they have the same Project, Feature,
// Ticket and wait class (waitClass): the rest of the status (the skill,
// the Session, the idle reasons after the first) can change while the
// user still hasn't acted.
type Wait struct {
	Project string `json:"project"`
	Feature string `json:"feature"`
	Ticket  string `json:"ticket,omitempty"`
	Class   string `json:"class"`
}

// WaitOf returns the wait s names: a Stop point (waiting), or an idle
// Feature whose first idle reason is a PR that waits for the merge. ok is
// false for every other status, and for a wait on a permission request,
// which begins when its request was made (Request.CreatedAt) and can't
// outlast a restart, since the Agent that asked exits with fh.
func WaitOf(s Status) (w Wait, ok bool) {
	w = Wait{Project: s.Project, Feature: s.Feature, Ticket: s.Ticket}
	switch {
	case s.Kind == Waiting && s.Reason == Permission:
		return Wait{}, false
	case s.Kind == Waiting:
		w.Class = waitClass(s.Reason)
	case s.Kind == Idle && s.Why.Reason == MergeWaits:
		w.Ticket, w.Class = s.Why.Ticket, waitClass(MergeWaits)
	default:
		return Wait{}, false
	}
	return w, true
}

// waitClass groups the reasons that are one wait from the user's side:
// a turn that ended for the user (asking, stuck, unsure, changes) and its
// Session exiting meanwhile; a PR that waits for the merge, before and
// after Autopilot records the Stop point Merge PR #N. Every other reason
// is a class of its own.
func waitClass(r Reason) string {
	switch r {
	case Asking, Stuck, Unsure, Changes, Exited:
		return "turn"
	case MergeWaits, Merge:
		return "merge"
	}
	return string(r)
}

// Key is whose Autopilot status it is: a Feature's, or one of the
// Project's own Stop points (autopilot.ProjectOwn). Those have no Feature,
// and a Project can wait at several at once (#703), so their reason tells
// them apart; a Feature's key has no reason, since its status changes it.
type Key struct {
	Project, Feature string
	Reason           Reason
}

// KeyOf returns s's Key.
func KeyOf(s Status) Key {
	if autopilot.ProjectOwn(s.Feature) {
		return Key{s.Project, "", s.Reason}
	}
	return Key{s.Project, s.Feature, ""}
}

// Stamp returns next with each Autopilot status's Since: kept from prev
// while the Feature's Autopilot status is the same, now when it changed or
// is new. A new tool call in the same turn is the same Autopilot status.
// It doesn't change next.
func Stamp(prev, next []Status, now time.Time) []Status {
	before := map[Key]Status{}
	for _, s := range prev {
		before[KeyOf(s)] = s
	}
	out := make([]Status, len(next))
	for i, s := range next {
		s.Since = now
		if p, ok := before[KeyOf(s)]; ok {
			same := p
			same.Since, same.Tool = now, s.Tool
			// Reasons is a slice, so Status has no ==.
			if reflect.DeepEqual(same, s) {
				s.Since = p.Since
			}
		}
		out[i] = s
	}
	return out
}
