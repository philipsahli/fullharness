// Package status works out each Feature's Autopilot status (GLOSSARY.md,
// ADR-0013) from the Autopilot history, the Issue tracker and the
// Sessions. It is pure logic with no I/O: internal/app reads the inputs and
// sends the result to the UI, which only draws it.
package status

import (
	"reflect"
	"slices"
	"time"

	"github.com/philipsahli/fullharness/internal/autopilot"
	"github.com/philipsahli/fullharness/internal/classify"
	"github.com/philipsahli/fullharness/internal/session"
	"github.com/philipsahli/fullharness/internal/tracker"
)

// Kind is one of the six Autopilot statuses.
type Kind string

const (
	Off     Kind = "off"     // Autopilot is off for the Project, or the Feature is not in Now
	Idle    Kind = "idle"    // in Now, nothing to start yet
	Running Kind = "running" // an Autopilot turn of the Feature runs
	Waiting Kind = "waiting" // at a Stop point, for the user
	Failed  Kind = "failed"  // a skill didn't start; Autopilot retries
	Done    Kind = "done"    // the Spec is closed and the retro turn ended done
)

// Reason says why an Autopilot status is waiting (the Stop point), off, or
// idle (the idle reason).
type Reason string

const (
	SpecApproval Reason = autopilot.ReasonSpecApproval // Approve spec
	Merge        Reason = autopilot.ReasonMerge
	Screenshot   Reason = autopilot.ReasonScreenshot // Screenshot review
	Exited       Reason = autopilot.ReasonExited     // the Session exited before its turn ended
	Rework       Reason = autopilot.ReasonRework     // Stuck after rework (#113)
	Conflicts    Reason = autopilot.ReasonConflicts  // a PR still conflicts with main after Autopilot's rebase turns
	Asking       Reason = Reason(classify.Asking)
	Stuck        Reason = Reason(classify.Stuck)
	Unsure       Reason = Reason(classify.Unsure)
	AutopilotOff Reason = "autopilot-off" // off: the Project has Autopilot off
	NotInNow     Reason = "not-in-now"    // off: the Feature is not in Roadmap Now
	// The idle reasons, in the order the first that applies is picked
	// (GLOSSARY.md, Autopilot status; ADR-0017). A Feature with a
	// Startable Ticket has ProjectBusy right after MergeWaits (#675).
	Updating   Reason = "updating"                // fh is updating, so Autopilot starts no turn
	MergeWaits Reason = "merge-waits"             // PR #N waits for your merge
	Blocked    Reason = "blocked"                 // Ticket #N blocked by #M
	NoSession  Reason = autopilot.ReasonNoSession // #N has a branch but no Session (ADR-0017)
	// AgentWorktree: #N's branch is in an Agent worktree, so Autopilot
	// never resumes it (ADR-0017). It sits right after NoSession.
	AgentWorktree    Reason = "agent-worktree"
	ProjectBusy      Reason = "project-busy"       // Project busy with #N: another Feature's Autopilot step holds the Project
	NothingToStart   Reason = "nothing-to-start"   // none of the above
	AllTicketsClosed Reason = "all-tickets-closed" // nothing to start, and the Spec waits for its close
	// Permission: the turn's Session waits on a permission request; the
	// turn still runs (#561).
	Permission Reason = "permission"
)

// Why is one idle reason with the numbers it names.
type Why struct {
	Reason Reason `json:"reason"`
	// Ticket is the Ticket whose PR waits for the merge, the one that is
	// blocked, or the one with a branch but no Session; Blocker is the
	// open Ticket a blocked one waits for.
	Ticket  string `json:"ticket,omitempty"`
	Blocker string `json:"blocker,omitempty"`
	PR      int    `json:"pr,omitempty"` // the PR that waits for the merge
	// Features are the Features whose Autopilot step holds the Project
	// (project-busy). One today; a list so that several running Features
	// fit in later (#349, #353).
	Features []string `json:"features,omitempty"`
}

// Status is one Feature's Autopilot status. Fields that don't apply to its
// Kind are empty.
type Status struct {
	Project string `json:"project"`
	Feature string `json:"feature"`
	Kind    Kind   `json:"kind"`
	// Skill and Ticket are the step it runs, waits after, or failed to
	// start; Ticket is empty for a step on the whole Feature.
	Skill   string `json:"skill,omitempty"`
	Ticket  string `json:"ticket,omitempty"`
	Reason  Reason `json:"reason,omitempty"`
	Session string `json:"session,omitempty"`
	Error   string `json:"error,omitempty"` // why the skill didn't start
	// Tool is the tool call a running turn's Session is on (the live
	// pulse, #205), or the one a permission wait asks to run; empty for
	// every other Autopilot status.
	Tool string `json:"tool,omitempty"`
	// Request is the Inbox item of a permission wait: the open request
	// the badge links to.
	Request string `json:"request,omitempty"`
	// OutsideNow marks a running turn of a Feature that left Roadmap Now:
	// the UI says "Session running outside Now" until the turn ends
	// (ADR-0013).
	OutsideNow bool `json:"outsideNow,omitempty"`
	// Why is an idle Feature's idle reason, the one the badge and the
	// Roadmap card show; Reason is its Reason. Reasons are every idle
	// reason that applies, in order, for the Feature page; Why is the
	// first. Both are empty for every other Kind.
	Why     Why   `json:"why,omitzero"`
	Reasons []Why `json:"reasons,omitempty"`
	// Since is when this Autopilot status began; Stamp sets it.
	Since time.Time `json:"since,omitzero"`
}

// Input is what one Project's Autopilot statuses are worked out from.
type Input struct {
	Project string
	On      bool // the Project's Autopilot switch
	// Features is the Project's board with Stages derived; nil when the
	// tracker can't be read.
	Features []tracker.Feature
	// History is Autopilot's history, oldest first; events of other
	// Projects are skipped.
	History  []autopilot.Event
	Sessions []session.Summary
	// Inbox is the open Inbox items, oldest first: a permission wait names
	// its Session's oldest request.
	Inbox []session.InboxItem
	// Updating: fh is updating and restarts in a moment, so Autopilot
	// starts no turn; an idle Feature says so.
	Updating bool
	// Holding is the Features whose Autopilot step holds the Project, from
	// the check the runner makes before it starts a turn
	// (autopilot.Runner.Holding), so the two can't disagree. At most one
	// today.
	Holding []string
	// Held is the step whose turn holds the Project once that turn no
	// longer runs: it ended at a Stop point, or its Session exited
	// (autopilot.Runner.WaitsForUser). nil while it runs or nothing holds.
	Held *autopilot.Step
	// NoSession is the Branches with no Session of the Features in Now,
	// from the check the runner makes before it resumes one
	// (autopilot.Runner.NoSessions), so the two can't disagree.
	NoSession []autopilot.NoSession
}

// Of returns the Autopilot status of each Feature in in.Features, in their
// order, then of each other Feature in the history whose turn still runs:
// a running turn shows even when the tracker can't be read. Since is left
// zero for Stamp.
func Of(in Input) []Status {
	last := map[string]autopilot.Event{}
	var order []string
	for _, e := range in.History {
		// An Update branch leaves the Feature where it was.
		if e.Project != in.Project || e.AsideFromSteps() {
			continue
		}
		if _, ok := last[e.Feature]; !ok {
			order = append(order, e.Feature)
		}
		last[e.Feature] = e
	}
	sessions := map[string]session.Summary{}
	for _, s := range in.Sessions {
		sessions[s.ID] = s
	}

	out := []Status{}
	listed := map[string]bool{}
	for i := range in.Features {
		f := &in.Features[i]
		listed[f.ID] = true
		e, ok := last[f.ID]
		out = append(out, of(in, f.ID, f, e, ok, sessions))
	}
	for _, id := range order {
		if listed[id] {
			continue
		}
		if st := of(in, id, nil, last[id], true, sessions); st.Kind == Running || st.Reason == Permission {
			out = append(out, st)
		}
	}
	return out
}

// of is Feature id's Autopilot status. f is nil when the tracker didn't
// list it; e is its latest event when hasEvent.
func of(in Input, id string, f *tracker.Feature, e autopilot.Event, hasEvent bool, sessions map[string]session.Summary) Status {
	st := Status{Project: in.Project, Feature: id}
	// fromEvent is st with kind, for the step e names.
	fromEvent := func(kind Kind, reason Reason) Status {
		st.Kind, st.Reason, st.Skill, st.Ticket, st.Session = kind, reason, e.Skill, e.Ticket, e.Session
		return st
	}
	s, open := sessions[e.Session]
	open = hasEvent && open && e.Session != ""

	// A turn that runs, runs on: neither the switch nor leaving Now stops
	// it (ADR-0013).
	if open && e.Kind == autopilot.KindSkill && s.State != session.Exited {
		st = fromEvent(Running, "")
		st.Tool = s.Tool
		st.OutsideNow = f != nil && f.Roadmap != tracker.RoadmapNow
		if s.Waiting == session.WaitingPermission {
			// A Stop point while the turn runs (GLOSSARY.md): it waits
			// for the user, named by the request the Inbox lists first.
			st.Kind, st.Reason, st.Tool = Waiting, Permission, ""
			if r := oldestRequest(in.Inbox, s.ID); r != nil {
				st.Tool, st.Request = r.Title, r.ID
			}
		}
		return st
	}
	if f == nil {
		st.Kind, st.Reason = Off, NotInNow
		return st
	}
	// Done is a fact about the Feature, so it holds outside Now too.
	if f.Closed && hasEvent && e.Kind == autopilot.KindClassified && e.Verdict == classify.Done && e.Skill == retroSkill() {
		st.Kind = Done
		return st
	}
	if f.Roadmap != tracker.RoadmapNow {
		st.Kind, st.Reason = Off, NotInNow
		return st
	}
	if !in.On {
		st.Kind, st.Reason = Off, AutopilotOff
		return st
	}
	// The runner holds the Project by its latest Action, which the
	// Feature's latest history event need not be (#675): the hold wins,
	// so the badge names the wait the Inbox's Resume item is about.
	if h := in.Held; h != nil && h.Project == in.Project && h.Feature == id {
		st.Kind, st.Skill, st.Ticket = Waiting, h.Skill, h.Ticket
		st.Session, st.Reason = heldTurn(in.History, *h)
		return st
	}
	if hasEvent {
		switch e.Kind {
		case autopilot.KindSkill:
			// Exited before its turn ended: Step records the wait on its
			// next look.
			if open && !ticketClosed(f, e.Ticket) {
				return fromEvent(Waiting, Exited)
			}
		case autopilot.KindStop:
			if stopHolds(f, e, open) {
				return fromEvent(Waiting, Reason(e.Reason))
			}
		case autopilot.KindFailed:
			st = fromEvent(Failed, "")
			st.Error = e.Error
			return st
		}
	}
	// An unapproved Spec waits for the user whether or not Step has
	// recorded it yet.
	if !f.Closed && f.Stage == tracker.StageSpec && !f.Approved {
		if next := tracker.FeatureStep(tracker.StageSpec); next != nil {
			st.Kind, st.Skill, st.Reason = Waiting, next.Skill, SpecApproval
			return st
		}
	}
	st.Kind = Idle
	st.Reasons = idleReasons(f, in.Updating, in.Holding, in.NoSession)
	st.Why = st.Reasons[0]
	st.Reason = st.Why.Reason
	return st
}

// idleReasons are the idle reasons of f that apply, in order; never
// empty. They say why nothing runs; they don't decide what Autopilot
// starts.
func idleReasons(f *tracker.Feature, updating bool, holding []string, noSession []autopilot.NoSession) []Why {
	var out []Why
	if updating {
		out = append(out, Why{Reason: Updating})
	}
	// An Open PR whose checks passed, also one opened by hand: the same
	// PRs that get a Merge PR #N Inbox item, less one that conflicts,
	// which gets Conflicts with main instead.
	for _, t := range f.Tickets {
		for _, pr := range t.PRs {
			if pr.State == tracker.PROpen && pr.Checks == tracker.ChecksPassed && pr.Merge != tracker.MergeDirty {
				out = append(out, Why{Reason: MergeWaits, Ticket: t.Number, PR: pr.Number})
			}
		}
	}
	// Another Feature's Autopilot step holds the Project; a Feature isn't
	// busy with itself.
	var busy []Why
	var others []string
	for _, id := range holding {
		if id != f.ID {
			others = append(others, id)
		}
	}
	if len(others) > 0 {
		busy = []Why{{Reason: ProjectBusy, Features: others}}
	}
	// A Feature with a Startable Ticket would start it but for the hold,
	// so the hold comes before its blocked Tickets and its branches with
	// no Session (#675). Without one, a blocked Ticket still keeps it idle
	// once the Project is free, so the hold comes after those.
	startable := slices.ContainsFunc(f.Tickets, func(t tracker.Ticket) bool { return t.Startable })
	if startable {
		out = append(out, busy...)
	}
	// A Ticket nobody has started that waits for an open blocker; the
	// first open one is named.
	for _, t := range f.Tickets {
		if t.Closed || t.Stage != tracker.StageTickets {
			continue
		}
		if i := slices.IndexFunc(t.Blockers, func(b tracker.Blocker) bool { return b.Open }); i >= 0 {
			out = append(out, Why{Reason: Blocked, Ticket: t.Number, Blocker: t.Blockers[i].Number})
		}
	}
	// A Ticket whose branch has work and nobody on it; one in an Agent
	// worktree, which Autopilot never resumes, after the rest.
	for _, agent := range []bool{false, true} {
		for _, b := range noSession {
			switch {
			case b.Feature != f.ID || b.Agent != agent:
			case agent:
				out = append(out, Why{Reason: AgentWorktree, Ticket: b.Ticket})
			default:
				out = append(out, Why{Reason: NoSession, Ticket: b.Ticket})
			}
		}
	}
	if !startable {
		out = append(out, busy...)
	}
	if len(out) > 0 {
		return out
	}
	allClosed := len(f.Tickets) > 0 && !slices.ContainsFunc(f.Tickets, func(t tracker.Ticket) bool { return !t.Closed })
	if allClosed && !f.Closed {
		return []Why{{Reason: AllTicketsClosed}}
	}
	return []Why{{Reason: NothingToStart}}
}

// WaitsAtReview reports whether a Stop point with reason r waits while
// its Ticket is open at Review, whatever Autopilot does on the Feature's
// other Tickets meanwhile: Screenshot review, merge, Stuck after rework
// and a PR that still conflicts with main. Every other Stop point but Approve spec waits only until
// something happens after it, since Autopilot holds the Project there
// (ADR-0009).
func (r Reason) WaitsAtReview() bool {
	return r == Screenshot || r == Merge || r == Rework || r == Conflicts
}

// stopHolds reports whether the recorded Stop point e still waits: the
// tracker answers for Approve spec and the Stop points at Review, the
// Session for the rest, until the board shows its Ticket closed.
func stopHolds(f *tracker.Feature, e autopilot.Event, open bool) bool {
	switch r := Reason(e.Reason); {
	case r == SpecApproval:
		return !f.Closed && f.Stage == tracker.StageSpec && !f.Approved
	case r.WaitsAtReview():
		return slices.ContainsFunc(f.Tickets, func(t tracker.Ticket) bool {
			return t.Number == e.Ticket && !t.Closed && t.Stage == tracker.StageReview
		})
	default:
		return open && !ticketClosed(f, e.Ticket)
	}
}

// ticketClosed reports whether the board lists Ticket number of f as
// closed. A wait on a closed Ticket's Session no longer holds the Project
// (#674), so it isn't the Feature's wait either (#675); a Ticket the
// board doesn't list, or a step on the whole Feature, still waits.
func ticketClosed(f *tracker.Feature, number string) bool {
	return number != "" && slices.ContainsFunc(f.Tickets, func(t tracker.Ticket) bool {
		return t.Number == number && t.Closed
	})
}

// heldTurn is the Session of step's latest turn in history and why it
// holds: the verdict it ended with, or Exited when it has none, as the
// runner reads it (autopilot.Runner.WaitsForUser: a turn with no verdict
// holds there only once its Session exited).
func heldTurn(history []autopilot.Event, step autopilot.Step) (string, Reason) {
	id, reason := "", Exited
	for _, e := range history {
		switch {
		case e.Step != step:
		case e.Kind == autopilot.KindSkill:
			id, reason = e.Session, Exited
		case e.Kind == autopilot.KindClassified:
			reason = Reason(e.Verdict)
		}
	}
	return id, reason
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

func retroSkill() string {
	if s := tracker.FeatureStep(tracker.StageShipped); s != nil {
		return s.Skill
	}
	return ""
}

// Stamp returns next with each Autopilot status's Since: kept from prev
// while the Feature's Autopilot status is the same, now when it changed or
// is new. A new tool call in the same turn is the same Autopilot status.
// It doesn't change next.
func Stamp(prev, next []Status, now time.Time) []Status {
	type key struct{ project, feature string }
	before := map[key]Status{}
	for _, s := range prev {
		before[key{s.Project, s.Feature}] = s
	}
	out := make([]Status, len(next))
	for i, s := range next {
		s.Since = now
		if p, ok := before[key{s.Project, s.Feature}]; ok {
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
