package autopilot

import (
	"cmp"
	"fmt"
	"slices"
	"strconv"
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
	// ReasonMergeWaits (#675). ReasonMachineBusy always follows
	// ReasonProjectBusy. ReasonNoSession sits after ReasonBlocked.
	ReasonUpdating   Reason = "updating"    // fh is updating, so Autopilot starts no turn
	ReasonMergeWaits Reason = "merge-waits" // PR #N waits for your merge
	ReasonBlocked    Reason = "blocked"     // Ticket #N blocked by #M
	// ReasonAgentWorktree: #N's branch is in an Agent worktree, so
	// Autopilot never resumes it (ADR-0017). It sits right after
	// ReasonNoSession.
	ReasonAgentWorktree    Reason = "agent-worktree"
	ReasonProjectBusy      Reason = "project-busy"       // Project busy with #N: other Features' turns take every turn slot, or the main tree
	ReasonMachineBusy      Reason = "machine-busy"       // Machine busy: the turns of all Projects reach the cap (ADR-0020)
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
// Autopilot holds the Feature there (ADR-0020).
func (r Reason) WaitsAtReview() bool {
	return r == ReasonScreenshot || r == ReasonMerge || r == ReasonRework || r == ReasonConflicts
}

// Why is one idle reason with the numbers it names.
type Why struct {
	Reason Reason `json:"reason"`
	// Ticket is the Ticket whose PR waits for the merge, the one that is
	// blocked, or the one with a branch but no Session; Blocker is the
	// open Ticket a blocked one waits for.
	Ticket  string `json:"ticket,omitempty"`
	Blocker string `json:"blocker,omitempty"`
	PR      int    `json:"pr,omitempty"` // the PR that waits for the merge
	// Features are the Features whose turns take the Project's turn slots,
	// or the main tree this Feature's turn needs (project-busy), in
	// ascending order (compareFeatures).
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
}

// OfProject reports whether s is the Project's own status, not a
// Feature's: the Roadmap candidates Stop point (#702), with no Feature.
func (s Status) OfProject() bool { return s.Feature == "" }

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

// MaxCandidates is how many Features one Roadmap candidates list names.
const MaxCandidates = 3

// Snapshot is what one Project's Autopilot decision is made from: values
// only, so Decide makes no git, gh or Session call.
type Snapshot struct {
	Project string
	On      bool // the Project's Autopilot switch
	// Board is the Project's board with Stages derived. NoBoard: it can't
	// be read; a turn that ended then still holds its Feature.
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
	// TurnLimit is how many Autopilot turns the Project runs at once, its
	// setting (ADR-0020). Below 1 counts as 1.
	TurnLimit int
	// MachineTurns is the Autopilot turns that run in all Projects, this
	// one's too (RunningTurns). MaxTurns is the cap on them, max_turns in
	// config.toml (ADR-0020); below 1 there is no cap.
	MachineTurns, MaxTurns int
	// SharedMainTree: the turns with no Ticket branch of every Feature run
	// in the main tree (the local tracker, ADR-0020), so one at a time.
	SharedMainTree bool
	// Now is the time of the snapshot: a Feature moved out of Now less
	// than LeftNowWait before it is no Roadmap candidate.
	Now time.Time
}

// Turn is a Feature's latest Autopilot turn, of Step in Session, while it
// runs or waits. Running is false once that turn ended at a Stop point or
// its Session exited first: Autopilot waits for the user there.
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
	// FeatureTurns is the turn of every Feature of the Project that runs or
	// waits at a Stop point, at most one per Feature, newest first; nil
	// when there is none. Each holds its Feature: Autopilot starts nothing
	// new for it (ADR-0020).
	FeatureTurns []Turn
	// Turns is the turn slots in use: those of FeatureTurns that run,
	// newest first; nil when none does. A turn that waits at a Stop point
	// takes none. There can be more than the TurnLimit.
	Turns []Turn
	// Candidates is the list of the Roadmap candidates Stop point the
	// Project waits at, also the last status in Statuses; nil when it
	// waits at none. RecordCandidates: that list is neither the one last
	// recorded nor the one last dismissed, so the runner records it, unless
	// its look starts a turn (#702).
	Candidates       []Candidate
	RecordCandidates bool
}

// Decide makes one Project's Autopilot decision from s.
func Decide(s Snapshot) Decision {
	sessions := map[string]session.Summary{}
	for _, x := range s.Sessions {
		sessions[x.ID] = x
	}
	var d Decision
	d.FeatureTurns = s.turns(sessions)
	for _, t := range d.FeatureTurns {
		if t.Running {
			d.Turns = append(d.Turns, t)
		}
	}
	last := map[string]Event{}
	var order []string
	for _, e := range s.History {
		// An Update branch leaves the Feature where it was; an event of the
		// whole Project (Roadmap candidates) is no Feature's.
		if e.Project != s.Project || e.AsideFromSteps() || e.OfProject() {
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
		d.Statuses = append(d.Statuses, s.featureStatus(d, f.ID, f, e, sessions))
	}
	for _, id := range order {
		if listed[id] {
			continue
		}
		e := last[id]
		if st := s.featureStatus(d, id, nil, &e, sessions); st.Kind == StatusRunning {
			d.Statuses = append(d.Statuses, st)
		}
	}
	s.idle(&d)
	return d
}

// idle adds the Project's Stop points for when Autopilot has nothing to
// build to d (#701): Roadmap candidates. They take no turn slot, so a
// Ticket that becomes Startable starts while they wait. The triage turn
// (#703) is the next thing to come here.
func (s Snapshot) idle(d *Decision) {
	list := s.candidates(d.FeatureTurns)
	if len(list) == 0 {
		return
	}
	same, show := CandidatesState(s.History, s.Project, CandidateIDs(list))
	d.Candidates, d.RecordCandidates = list, !same
	// Only a list the runner recorded shows, and only until Autopilot
	// starts a skill. It records only in a look that starts no turn, so the
	// status can't show the list in the moment between two turns of one
	// Ticket, when the board has nothing Startable but the runner is about
	// to start the review; and an unchanged list stays away after that.
	if show {
		d.Statuses = append(d.Statuses, Status{Project: s.Project, Kind: StatusWaiting, Reason: ReasonRoadmapCandidates, Candidates: list})
	}
}

// CandidatesState says how project's history stands to the Roadmap
// candidates list ids. same: the latest list Autopilot recorded or the
// user dismissed is ids, so it isn't recorded again (#701: only a new
// list is). show: that is a record, and Autopilot started no skill since,
// so the Stop point waits. The time of a skill is compared, not its
// place: the status goroutine gets the history grouped per Feature.
func CandidatesState(history []Event, project string, ids []string) (same, show bool) {
	last, ok := LastCandidates(history, project)
	if !ok || !slices.Equal(last.Candidates, ids) {
		return false, false
	}
	if last.Kind == KindUser {
		return true, false // dismissed: back only once the board makes another list
	}
	for _, e := range history {
		if e.Project == project && e.Kind == KindSkill && e.Time.After(last.Time) {
			return true, false
		}
	}
	return true, true
}

// LeftNowWait is how long a Feature the user moved out of Now is no
// Roadmap candidate: proposing it back at once would undo the move.
const LeftNowWait = 7 * 24 * time.Hour

// leftNow is when the user last moved each Feature of project out of Now
// with fh (AnswerLeftNow). A move made outside fh, such as a label edited
// on GitHub, isn't in the history.
func leftNow(history []Event, project string) map[string]time.Time {
	out := map[string]time.Time{}
	for _, e := range history {
		if e.OfProject() && e.Project == project && e.Kind == KindUser && e.Answer == AnswerLeftNow && len(e.Candidates) == 1 {
			if at := out[e.Candidates[0]]; e.Time.After(at) {
				out[e.Candidates[0]] = e.Time
			}
		}
	}
	return out
}

// candidates is the Project's Roadmap candidates, when Autopilot has
// nothing to build: it is on, the board was read, fh isn't updating, no
// turn runs or waits at a Stop point (held, the FeatureTurns), and no
// Feature in Now has a Startable Ticket.
// First the open Features in Next, then the approved Specs outside Now
// with ready-for-agent Tickets, each in board order, at most
// MaxCandidates. A Feature the user moved out of Now with fh less than
// LeftNowWait before s.Now is left out.
func (s Snapshot) candidates(held []Turn) []Candidate {
	if !s.On || s.NoBoard || s.Updating || len(held) > 0 {
		return nil
	}
	for _, f := range s.Board {
		if !f.Closed && f.Roadmap == tracker.RoadmapNow && slices.ContainsFunc(f.Tickets, func(t tracker.Ticket) bool { return t.Startable }) {
			return nil
		}
	}
	left := leftNow(s.History, s.Project)
	var out []Candidate
	add := func(f tracker.Feature, ready int) {
		if at, ok := left[f.ID]; ok && s.Now.Sub(at) < LeftNowWait {
			return
		}
		if len(out) < MaxCandidates {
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

// LastCandidates is project's latest Roadmap candidates list in history
// that Autopilot recorded (KindStop) or the user dismissed (KindUser); ok
// is false when there is none. An Accept is neither: the list it leaves
// once the board moved the Feature to Now is another list.
func LastCandidates(history []Event, project string) (e Event, ok bool) {
	for i := len(history) - 1; i >= 0; i-- {
		h := history[i]
		if h.Project != project || !h.OfProject() || h.Reason != ReasonRoadmapCandidates {
			continue
		}
		if h.Kind == KindStop || (h.Kind == KindUser && h.Answer == AnswerDismiss) {
			return h, true
		}
	}
	return Event{}, false
}

// turns is, of the latest Action of each Feature, newest first, each turn
// that holds its Feature.
func (s Snapshot) turns(sessions map[string]session.Summary) []Turn {
	var out []Turn
	for _, a := range latestActions(s.Actions) {
		if a.Project != s.Project {
			continue
		}
		if t, ok := s.holds(a, sessions); ok {
			out = append(out, t)
		}
	}
	return out
}

// latestActions is the latest Action of each Feature of each Project,
// newest first.
func latestActions(actions []Action) []Action {
	var out []Action
	seen := map[[2]string]bool{}
	for i := len(actions) - 1; i >= 0; i-- {
		a := actions[i]
		if k := [2]string{a.Project, a.Feature}; !seen[k] {
			seen[k] = true
			out = append(out, a)
		}
	}
	return out
}

// RunningTurns is how many Autopilot turns run in all Projects: what the
// cap across Projects counts (ADR-0020). It is the sum of len(Decision.Turns)
// over the Projects, also those with Autopilot off by now, and needs no
// board: a turn that runs counts wherever its Feature is. The runner and
// the Autopilot status both count with it.
func RunningTurns(actions []Action, sessions []session.Summary) int {
	state := map[string]string{}
	for _, x := range sessions {
		state[x.ID] = x.State
	}
	n := 0
	for _, a := range latestActions(actions) {
		if st, open := state[a.Session]; open && a.runs(st) {
			n++
		}
	}
	return n
}

// runs reports whether a's turn still runs in its Session, which is in
// state. Between the turn's end and its verdict it does; in a Session that
// was reopened after it exited mid-turn it doesn't.
func (a Action) runs(state string) bool {
	return a.Verdict == "" && !a.Exited && state != session.Exited
}

// limit is the TurnLimit, at least 1.
func (s Snapshot) limit() int { return max(s.TurnLimit, 1) }

// holds reports whether a's turn still holds its Feature: its last turn
// didn't end done. That covers a Session still working, one waiting on a
// permission, a question to the user, and a Session that exited before its
// turn ended, also once it is open again: each waits for the user, across
// restarts. Closing that Session frees the Feature.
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
	case a.runs(x.State):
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
// d has the Project's turns; f is nil when the board didn't list the
// Feature; latest is its latest event, nil when it has none.
func (s Snapshot) featureStatus(d Decision, id string, f *tracker.Feature, latest *Event, sessions map[string]session.Summary) Status {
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
	if open && e.Kind == KindSkill && x.State != session.Exited && !s.exited(e) {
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
	// The Feature is held by its latest Action, which its latest history
	// event need not be (#675): the hold wins, so the badge names the wait
	// the Inbox's Resume item is about. It shows also while other Features'
	// turns run (#351).
	for _, t := range d.FeatureTurns {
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
	st.Reasons = s.idleReasons(f, d.Turns)
	st.Why = st.Reasons[0]
	st.Reason = st.Why.Reason
	return st
}

// exited reports whether the Session of the skill event e exited before
// that turn ended (Action.Exited), though it may be open again.
func (s Snapshot) exited(e Event) bool {
	for i := len(s.Actions) - 1; i >= 0; i-- {
		if a := s.Actions[i]; a.Session == e.Session && a.Step == e.Step {
			return a.Exited
		}
	}
	return false
}

// startsFeatureTurn reports whether f's next step is one of the whole
// Feature that Autopilot takes (Runner.stepFeature): to-tickets on an
// approved Spec, or the retro of a closed one it worked on.
func (s Snapshot) startsFeatureTurn(f *tracker.Feature) bool {
	stage := tracker.StageSpec
	if f.Closed {
		stage = tracker.StageShipped
	} else if f.Stage != tracker.StageSpec || !f.Approved {
		return false
	}
	next := tracker.FeatureStep(stage)
	if next == nil {
		return false
	}
	worked := !f.Closed
	for _, a := range s.Actions {
		if a.Project != s.Project || a.Feature != f.ID {
			continue
		}
		if a.Ticket == "" && a.Skill == next.Skill {
			return false // taken already
		}
		worked = true
	}
	return worked
}

// idleReasons are the idle reasons of f that apply, in order; never
// empty. They say why nothing runs; they don't decide what Autopilot
// starts. slots is the turn slots in use.
func (s Snapshot) idleReasons(f *tracker.Feature, slots []Turn) []Why {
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
	// Other Features' turns take every turn slot of the Project, or of the
	// machine; a Feature isn't busy with itself. Project busy comes first,
	// because the user can change that limit on the screen (ADR-0020).
	var busy []Why
	var others, by []string
	full := len(slots) >= s.limit()
	// With a turn slot free, f's turn can still wait for another Feature's
	// in the main tree the two share.
	sharesTree := s.SharedMainTree && s.startsFeatureTurn(f)
	for _, t := range slots {
		if t.Step.Feature == f.ID {
			continue
		}
		others = append(others, t.Step.Feature)
		if full || sharesTree && t.Step.Ticket == "" {
			by = append(by, t.Step.Feature)
		}
	}
	if len(by) > 0 {
		slices.SortFunc(by, compareFeatures)
		busy = append(busy, Why{Reason: ReasonProjectBusy, Features: by})
	}
	if own := len(slots) - len(others); atCap(s.MachineTurns, s.MaxTurns) && s.MachineTurns > own {
		busy = append(busy, Why{Reason: ReasonMachineBusy})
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

// compareFeatures orders Feature ids: issue numbers by value, so 9 comes
// before 10, then the local tracker's folder names by name.
func compareFeatures(a, b string) int {
	x, errA := strconv.Atoi(a)
	y, errB := strconv.Atoi(b)
	switch {
	case errA == nil && errB == nil:
		return cmp.Compare(x, y)
	case errA == nil:
		return -1
	case errB == nil:
		return 1
	}
	return cmp.Compare(a, b)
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
