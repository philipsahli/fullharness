package autopilot

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/philipsahli/fullharness/internal/classify"
	"github.com/philipsahli/fullharness/internal/session"
	"github.com/philipsahli/fullharness/internal/tracker"
)

// The Autopilot decision (ADR 0030): what Autopilot waits on, and why each
// Feature is where it is, worked out once from one snapshot of values. It
// is the only code that reads both the Actions and the Autopilot history.
// The Autopilot status (package status) adds only the live layer on top:
// the running tool call and an open permission request.

// StatusKind is one of the six Autopilot statuses.
type StatusKind string

const (
	StatusOff     StatusKind = "off"     // Autopilot is off for the Project, or the Feature is not in Now
	StatusIdle    StatusKind = "idle"    // in Now, nothing to start yet
	StatusRunning StatusKind = "running" // an Autopilot turn of the Feature runs
	StatusWaiting StatusKind = "waiting" // at a Stop point, for the user
	StatusFailed  StatusKind = "failed"  // a skill didn't start; Autopilot retries
	StatusDone    StatusKind = "done"    // the Spec is closed and the retro turn ended done
)

// Reason says why an Autopilot status is waiting (the Stop point), off, or
// idle (the idle reason). The Stop point reasons Autopilot records
// (ReasonSpecApproval to ReasonNoSession) are Reasons too.
type Reason string

const (
	ReasonAsking Reason = Reason(classify.Asking)
	ReasonStuck  Reason = Reason(classify.Stuck)
	ReasonUnsure Reason = Reason(classify.Unsure)
	// ReasonChanges: the review found problems; the flow graph names its
	// Stop point.
	ReasonChanges Reason = Reason(classify.Changes)
	// ReasonCloseSpec: the flow graph's Stop point before the Spec is
	// closed.
	ReasonCloseSpec    Reason = "close-spec"
	ReasonAutopilotOff Reason = "autopilot-off" // off: the Project has Autopilot off
	ReasonNotInNow     Reason = "not-in-now"    // off: the Feature is not in Roadmap Now
	// The idle reasons, in the order the first that applies is picked
	// (GLOSSARY.md, Autopilot status; ADR-0017). A Feature with a
	// Startable Ticket has ReasonProjectBusy right after
	// ReasonMergeWaits (#675). ReasonNoSession sits after ReasonBlocked.
	ReasonUpdating   Reason = "updating"    // fh is updating, so Autopilot starts no turn
	ReasonMergeWaits Reason = "merge-waits" // PR #N waits for your merge
	ReasonBlocked    Reason = "blocked"     // Ticket #N blocked by #M
	// ReasonAgentWorktree: #N's branch is in an Agent worktree, so
	// Autopilot never resumes it (ADR-0017). It sits right after
	// ReasonNoSession.
	ReasonAgentWorktree    Reason = "agent-worktree"
	ReasonProjectBusy      Reason = "project-busy"       // Project busy with #N: other Features' turns take every turn slot
	ReasonNothingToStart   Reason = "nothing-to-start"   // none of the above
	ReasonAllTicketsClosed Reason = "all-tickets-closed" // nothing to start, and the Spec waits for its close
	// ReasonPermission: the turn's Session waits on a permission request;
	// the turn still runs (#561). Only the live layer sets it.
	ReasonPermission Reason = "permission"
)

// WaitsAtReview reports whether a Stop point with reason r waits while
// its Ticket is open at Review, whatever Autopilot does on the Feature's
// other Tickets meanwhile: Screenshot review, merge, Stuck after rework
// and a PR that still conflicts with main. Every other Stop point but
// Approve spec waits only until something happens after it, since
// Autopilot holds the Project there (ADR-0009).
func (r Reason) WaitsAtReview() bool {
	return r == ReasonScreenshot || r == ReasonMerge || r == ReasonRework || r == ReasonConflicts
}

// Why is one idle reason with the numbers it names.
type Why struct {
	Reason Reason `json:"reason"`
	// Ticket is the Ticket whose PR waits for the merge, the one that is
	// blocked, or the one with a branch but no Session; for project-busy,
	// the issue of the triage turn that takes a turn slot. Blocker is the
	// open Ticket a blocked one waits for.
	Ticket  string `json:"ticket,omitempty"`
	Blocker string `json:"blocker,omitempty"`
	PR      int    `json:"pr,omitempty"` // the PR that waits for the merge
	// Features are the Features whose turns take the Project's turn slots
	// (project-busy).
	Features []string `json:"features,omitempty"`
}

// Status is one Feature's Autopilot status. Fields that don't apply to its
// Kind are empty. Decide leaves the live layer (Tool, Request, and a
// permission wait) empty.
type Status struct {
	Project string     `json:"project"`
	Feature string     `json:"feature"`
	Kind    StatusKind `json:"kind"`
	// Skill and Ticket are the step it runs, waits after, or failed to
	// start; Ticket is empty for a step on the whole Feature.
	Skill   string `json:"skill,omitempty"`
	Ticket  string `json:"ticket,omitempty"`
	Reason  Reason `json:"reason,omitempty"`
	Session string `json:"session,omitempty"`
	// Error is why the skill didn't start, or, at a Triage proposal, why
	// writing it failed (#704).
	Error string `json:"error,omitempty"`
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
	// Since is when this Autopilot status began; status.Stamp sets it.
	Since time.Time `json:"since,omitzero"`
	// WaitingSince is when the wait for the user this status names began
	// (status.WaitOf, #710): it outlasts a change of Autopilot status that doesn't
	// end the wait, and a restart. Zero when the status waits for nothing.
	WaitingSince time.Time `json:"waitingSince,omitzero"`
	// Candidates is the list of the Project's Roadmap candidates Stop
	// point (#702), whose status has no Feature; empty for every other
	// status.
	Candidates []Candidate `json:"candidates,omitempty"`
	// Triage is the proposal of the Project's Triage proposal Stop point
	// (#703), whose status has no Feature and whose Ticket is the issue;
	// nil for every other status.
	Triage *TriageProposal `json:"triage,omitempty"`
}

// Candidate is one Feature the Roadmap candidates Stop point proposes to
// move to Now, read from the board: no Agent turn chose it (#701).
type Candidate struct {
	Feature string `json:"feature"`
	Ref     string `json:"ref,omitempty"`
	Title   string `json:"title,omitempty"`
	// Why is the one-line reason the Inbox shows, e.g. "in Next, 2 ready
	// Tickets" or "approved Spec with 3 ready Tickets".
	Why string `json:"why"`
}

// maxCandidates is how many Features one Roadmap candidates list names.
const maxCandidates = 3

// ProjectOwn reports whether feature, the Feature of a Step, Event or
// Status, names one of the Project's own Stop points rather than a
// Feature's: Roadmap candidates (#702) and Triage proposal (#703) have no
// Feature.
func ProjectOwn(feature string) bool { return feature == "" }

// Snapshot is what one Project's Autopilot decision is made from: values
// only, so Decide makes no git, gh or Session call.
type Snapshot struct {
	Project string
	On      bool // the Project's Autopilot switch
	// Board is the Project's board with Stages derived. NoBoard: it can't
	// be read; a turn that ended then still holds its turn slot.
	Board   []tracker.Feature
	NoBoard bool
	// Actions and History are Autopilot's record, oldest first; entries of
	// other Projects are skipped.
	Actions  []Action
	History  []Event
	Sessions []session.Summary
	// Updating: fh is updating and restarts in a moment, so Autopilot
	// starts no turn; an idle Feature says so.
	Updating bool
	// NoSession is the Branches with no Session of the Features in Now
	// (Runner.NoSessions, which reads git).
	NoSession []NoSession
	// TurnLimit is how many Autopilot turns the Project runs at once; 1
	// today (ADR-0009), raised by #320. Below 1 counts as 1.
	TurnLimit int
	// Untriaged is the board's Needs triage group, newest first, and Now
	// the time of the snapshot: the triage turn reads both (#703). With no
	// Untriaged issue no triage turn starts.
	Untriaged []tracker.Untriaged
	Now       time.Time
}

// Turn is one turn slot in use: the turn of Step in Session holds it.
// Running is false once that turn ended at a Stop point or its Session
// exited first: Autopilot waits for the user there.
type Turn struct {
	Step    Step
	Session string
	Running bool
	// Reason is why an ended turn waits: its verdict, or ReasonExited when
	// its Session exited first. Empty while it runs.
	Reason Reason
}

// Decision is one Project's Autopilot decision.
type Decision struct {
	// Statuses is the Autopilot status of each Feature on the board, in its
	// order, then of each other Feature in the history whose turn still
	// runs: a running turn shows even when the board can't be read.
	Statuses []Status
	// Turns is the turn slots in use, newest first; nil when none is.
	Turns []Turn
	// Candidates is the list of the Roadmap candidates Stop point the
	// Project waits at, also the last status in Statuses; nil when it
	// waits at none. RecordCandidates: that list is neither the one last
	// recorded nor the one last dismissed, so the runner records it, unless
	// its look starts a turn (#702).
	Candidates       []Candidate
	RecordCandidates bool
	// Triage is the Untriaged issue the runner starts a triage turn on
	// when its look starts nothing else (#703); nil for none.
	Triage *tracker.Untriaged
}

// Decide makes one Project's Autopilot decision from s.
func Decide(s Snapshot) Decision {
	sessions := map[string]session.Summary{}
	for _, x := range s.Sessions {
		sessions[x.ID] = x
	}
	d := Decision{Turns: s.turns(sessions)}
	last := map[string]Event{}
	var order []string
	for _, e := range s.History {
		// An Update branch leaves the Feature where it was; an event of the
		// whole Project (Roadmap candidates) is no Feature's.
		if e.Project != s.Project || e.AsideFromSteps() || ProjectOwn(e.Feature) {
			continue
		}
		if _, ok := last[e.Feature]; !ok {
			order = append(order, e.Feature)
		}
		last[e.Feature] = e
	}

	d.Statuses = []Status{}
	listed := map[string]bool{}
	for i := range s.Board {
		f := &s.Board[i]
		listed[f.ID] = true
		var e *Event
		if x, ok := last[f.ID]; ok {
			e = &x
		}
		d.Statuses = append(d.Statuses, s.featureStatus(d.Turns, f.ID, f, e, sessions))
	}
	for _, id := range order {
		if listed[id] {
			continue
		}
		e := last[id]
		if st := s.featureStatus(d.Turns, id, nil, &e, sessions); st.Kind == StatusRunning {
			d.Statuses = append(d.Statuses, st)
		}
	}
	s.idle(&d)
	return d
}

// idle adds the Project's Stop points for when Autopilot has nothing to
// build to d (#701): Roadmap candidates, then each open Triage proposal.
// They take no turn slot, so a Ticket that becomes Startable starts while
// they wait. It also picks the issue of the next triage turn (#703).
func (s Snapshot) idle(d *Decision) {
	s.addCandidates(d)
	for _, e := range s.openProposals() {
		d.Statuses = append(d.Statuses, s.proposalStatus(e))
	}
	d.Triage = s.triage(d.Turns)
}

// addCandidates adds the Roadmap candidates Stop point to d, unless the
// user dismissed the same list.
func (s Snapshot) addCandidates(d *Decision) {
	list := s.candidates(d.Turns)
	if len(list) == 0 {
		return
	}
	ids := CandidateIDs(list)
	last, ok := lastCandidates(s.History, s.Project)
	same := ok && slices.Equal(last.Candidates, ids)
	if same && last.Kind == KindUser {
		return // dismissed: back only once the board makes another list
	}
	d.Candidates, d.RecordCandidates = list, !same
	d.Statuses = append(d.Statuses, Status{Project: s.Project, Kind: StatusWaiting, Reason: ReasonRoadmapCandidates, Candidates: list})
}

// mayIdle reports whether Autopilot has nothing to build, so it may
// propose: it is on, the board was read, fh isn't updating, no turn takes
// a turn slot, and no Feature in Now has a Startable Ticket.
func (s Snapshot) mayIdle(held []Turn) bool {
	if !s.On || s.NoBoard || s.Updating || len(held) > 0 {
		return false
	}
	return !slices.ContainsFunc(s.Board, func(f tracker.Feature) bool {
		return !f.Closed && f.Roadmap == tracker.RoadmapNow && slices.ContainsFunc(f.Tickets, func(t tracker.Ticket) bool { return t.Startable })
	})
}

// candidates is the Project's Roadmap candidates, when Autopilot has
// nothing to build (mayIdle). First the open Features in Next, then the
// approved Specs outside Now with ready-for-agent Tickets, each in board
// order, at most maxCandidates.
func (s Snapshot) candidates(held []Turn) []Candidate {
	if !s.mayIdle(held) {
		return nil
	}
	var out []Candidate
	add := func(f tracker.Feature, ready int) {
		if len(out) < maxCandidates {
			out = append(out, Candidate{Feature: f.ID, Ref: f.Ref, Title: f.Title, Why: candidateWhy(f, ready)})
		}
	}
	for _, f := range s.Board {
		if !f.Closed && f.Roadmap == tracker.RoadmapNext {
			add(f, readyTickets(f))
		}
	}
	for _, f := range s.Board {
		if n := readyTickets(f); !f.Closed && f.Roadmap != tracker.RoadmapNow && f.Roadmap != tracker.RoadmapNext && f.Approved && n > 0 {
			add(f, n)
		}
	}
	return out
}

// readyTickets counts f's open Tickets labelled ready-for-agent.
func readyTickets(f tracker.Feature) int {
	n := 0
	for _, t := range f.Tickets {
		if !t.Closed && t.Label == tracker.ReadyLabel {
			n++
		}
	}
	return n
}

// candidateWhy is the one-line reason f, with ready ready-for-agent
// Tickets, is a Roadmap candidate.
func candidateWhy(f tracker.Feature, ready int) string {
	var parts []string
	if f.Roadmap == tracker.RoadmapNext {
		parts = append(parts, "in Next")
	}
	if ready > 0 {
		n := fmt.Sprintf("%d ready Ticket", ready)
		if ready > 1 {
			n += "s"
		}
		if f.Approved {
			n = "approved Spec with " + n
		}
		parts = append(parts, n)
	}
	return strings.Join(parts, ", ")
}

// CandidateIDs are the Features of list, in its order: what a Roadmap
// candidates event records.
func CandidateIDs(list []Candidate) []string {
	out := make([]string, len(list))
	for i, c := range list {
		out[i] = c.Feature
	}
	return out
}

// lastCandidates is project's latest Roadmap candidates list in history
// that Autopilot recorded (KindStop) or the user dismissed (KindUser); ok
// is false when there is none. An Accept is neither: the list it leaves
// once the board moved the Feature to Now is another list.
func lastCandidates(history []Event, project string) (e Event, ok bool) {
	for i := len(history) - 1; i >= 0; i-- {
		h := history[i]
		if h.Project != project || !ProjectOwn(h.Feature) || h.Reason != ReasonRoadmapCandidates {
			continue
		}
		if h.Kind == KindStop || (h.Kind == KindUser && h.Answer == AnswerDismiss) {
			return h, true
		}
	}
	return Event{}, false
}

// turns is the turn slots in use: of the latest Action of each Feature,
// newest first, the first TurnLimit, each while its turn holds. With a
// limit of 1 that is the Project's latest Action. The runner holds the
// Project while every turn slot is in use (Runner.Step).
func (s Snapshot) turns(sessions map[string]session.Summary) []Turn {
	seen := map[string]bool{}
	var out []Turn
	for i := len(s.Actions) - 1; i >= 0 && len(seen) < s.limit(); i-- {
		a := s.Actions[i]
		if a.Project != s.Project || seen[a.Feature] {
			continue
		}
		seen[a.Feature] = true
		if t, ok := s.holds(a, sessions); ok {
			out = append(out, t)
		}
	}
	return out
}

// limit is the TurnLimit, at least 1.
func (s Snapshot) limit() int { return max(s.TurnLimit, 1) }

// holds reports whether a's turn still takes a turn slot: its last turn
// didn't end done. That covers a Session still working, one waiting on a
// permission, a question to the user, and a Session that exited before its
// turn ended: each waits for the user, across restarts. Closing that
// Session hands the slot back.
//
// A Feature that left Roadmap Now holds only while its turn runs; once
// that turn ended, the left-behind Session stays open for the user
// (ADR-0013). The same goes for a turn whose Ticket is closed by now
// (#674). A board that can't be read leaves an ended turn holding.
func (s Snapshot) holds(a Action, sessions map[string]session.Summary) (Turn, bool) {
	if a.Verdict == classify.Done || reviewFailed(a) {
		return Turn{}, false
	}
	x, ok := sessions[a.Session]
	if !ok {
		return Turn{}, false // gone: the user closed it and took the step over
	}
	t := Turn{Step: a.Step, Session: a.Session}
	switch {
	case a.Verdict == "" && x.State != session.Exited:
		t.Running = true
		return t, true
	case a.Verdict == "":
		t.Reason = ReasonExited
	default:
		// This Action's own verdict: an earlier turn of the same step in
		// the same Session (a revise) has its own Action.
		t.Reason = Reason(a.Verdict)
	}
	if s.NoBoard {
		return t, true
	}
	// The wait was for a Ticket finished outside its Session, e.g. its PR
	// merged by hand (#674): nothing is left to answer there.
	if ticketClosed(s.Board, a.Step) || !inNow(s.Board, a.Feature) {
		return Turn{}, false
	}
	return t, true
}

// featureStatus is Feature id's Autopilot status, without the live layer.
// held is the turn slots in use; f is nil when the board didn't list the
// Feature; latest is its latest event, nil when it has none.
func (s Snapshot) featureStatus(held []Turn, id string, f *tracker.Feature, latest *Event, sessions map[string]session.Summary) Status {
	st := Status{Project: s.Project, Feature: id}
	hasEvent := latest != nil
	var e Event
	if hasEvent {
		e = *latest
	}
	// fromEvent is st with kind, for the step e names.
	fromEvent := func(kind StatusKind, reason Reason) Status {
		st.Kind, st.Reason, st.Skill, st.Ticket, st.Session = kind, reason, e.Skill, e.Ticket, e.Session
		return st
	}
	x, open := sessions[e.Session]
	open = hasEvent && open && e.Session != ""

	// A turn that runs, runs on: neither the switch nor leaving Now stops
	// it (ADR-0013).
	if open && e.Kind == KindSkill && x.State != session.Exited {
		st = fromEvent(StatusRunning, "")
		st.OutsideNow = f != nil && f.Roadmap != tracker.RoadmapNow
		return st
	}
	if f == nil {
		st.Kind, st.Reason = StatusOff, ReasonNotInNow
		return st
	}
	// Done is a fact about the Feature, so it holds outside Now too.
	if f.Closed && hasEvent && e.Kind == KindClassified && e.Verdict == classify.Done && e.Skill == retroSkill() {
		st.Kind = StatusDone
		return st
	}
	if f.Roadmap != tracker.RoadmapNow {
		st.Kind, st.Reason = StatusOff, ReasonNotInNow
		return st
	}
	if !s.On {
		st.Kind, st.Reason = StatusOff, ReasonAutopilotOff
		return st
	}
	// A turn slot is held by the latest Action, which the Feature's latest
	// history event need not be (#675): the hold wins, so the badge names
	// the wait the Inbox's Resume item is about.
	for _, t := range held {
		if !t.Running && t.Step.Feature == id {
			st.Kind, st.Skill, st.Ticket = StatusWaiting, t.Step.Skill, t.Step.Ticket
			st.Session, st.Reason = t.Session, t.Reason
			return st
		}
	}
	if hasEvent {
		switch e.Kind {
		case KindSkill:
			// Exited before its turn ended: Step records the wait on its
			// next look.
			if open && !ticketClosed(s.Board, e.Step) {
				return fromEvent(StatusWaiting, ReasonExited)
			}
		case KindStop:
			if stopHolds(f, e, open) {
				return fromEvent(StatusWaiting, Reason(e.Reason))
			}
		case KindFailed:
			st = fromEvent(StatusFailed, "")
			st.Error = e.Error
			return st
		}
	}
	// An unapproved Spec waits for the user whether or not Step has
	// recorded it yet.
	if !f.Closed && f.Stage == tracker.StageSpec && !f.Approved {
		if next := tracker.FeatureStep(tracker.StageSpec); next != nil {
			st.Kind, st.Skill, st.Reason = StatusWaiting, next.Skill, ReasonSpecApproval
			return st
		}
	}
	st.Kind = StatusIdle
	st.Reasons = s.idleReasons(f, held)
	st.Why = st.Reasons[0]
	st.Reason = st.Why.Reason
	return st
}

// idleReasons are the idle reasons of f that apply, in order; never
// empty. They say why nothing runs; they don't decide what Autopilot
// starts.
func (s Snapshot) idleReasons(f *tracker.Feature, held []Turn) []Why {
	var out []Why
	if s.Updating {
		out = append(out, Why{Reason: ReasonUpdating})
	}
	// An Open PR whose checks passed, also one opened by hand: the same
	// PRs that get a Merge PR #N Inbox item, less one that conflicts,
	// which gets Conflicts with main instead.
	for _, t := range f.Tickets {
		for _, pr := range t.PRs {
			if pr.State == tracker.PROpen && pr.Checks == tracker.ChecksPassed && pr.Merge != tracker.MergeDirty {
				out = append(out, Why{Reason: ReasonMergeWaits, Ticket: t.Number, PR: pr.Number})
			}
		}
	}
	// Other Features' turns take every turn slot; a Feature isn't busy
	// with itself.
	var busy []Why
	if len(held) >= s.limit() {
		var others []string
		triage := ""
		for _, t := range held {
			switch {
			case t.Step.isTriage():
				triage = t.Step.Ticket // a triage turn, which has no Feature (#703)
			case t.Step.Feature != f.ID:
				others = append(others, t.Step.Feature)
			}
		}
		if len(others) > 0 || triage != "" {
			busy = []Why{{Reason: ReasonProjectBusy, Features: others, Ticket: triage}}
		}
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
			out = append(out, Why{Reason: ReasonBlocked, Ticket: t.Number, Blocker: t.Blockers[i].Number})
		}
	}
	// A Ticket whose branch has work and nobody on it; one in an Agent
	// worktree, which Autopilot never resumes, after the rest.
	for _, agent := range []bool{false, true} {
		for _, b := range s.NoSession {
			switch {
			case b.Feature != f.ID || b.Agent != agent:
			case agent:
				out = append(out, Why{Reason: ReasonAgentWorktree, Ticket: b.Ticket})
			default:
				out = append(out, Why{Reason: ReasonNoSession, Ticket: b.Ticket})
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
		return []Why{{Reason: ReasonAllTicketsClosed}}
	}
	return []Why{{Reason: ReasonNothingToStart}}
}

// stopHolds reports whether the recorded Stop point e still waits: the
// tracker answers for Approve spec and the Stop points at Review, the
// Session for the rest, until the board shows its Ticket closed.
func stopHolds(f *tracker.Feature, e Event, open bool) bool {
	switch r := Reason(e.Reason); {
	case r == ReasonSpecApproval:
		return !f.Closed && f.Stage == tracker.StageSpec && !f.Approved
	case r.WaitsAtReview():
		return slices.ContainsFunc(f.Tickets, func(t tracker.Ticket) bool {
			return t.Number == e.Ticket && !t.Closed && t.Stage == tracker.StageReview
		})
	default:
		return open && !ticketClosed([]tracker.Feature{*f}, e.Step)
	}
}

func retroSkill() string {
	if s := tracker.FeatureStep(tracker.StageShipped); s != nil {
		return s.Skill
	}
	return ""
}
