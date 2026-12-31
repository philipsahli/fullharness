// Package autopilot moves Features on by itself (ADR-0009). For Features in
// Roadmap Now, in Projects where the user turned Autopilot on, it starts the
// next step from the next-step rule (tracker/next.go) when a turn of its
// own Session ends, or when the tracker shows new work. It runs up to
// the Project's setting of turns at once, one per Feature, and a Stop point
// holds its Feature (ADR-0020).
package autopilot

import (
	"context"
	"log/slog"
	"slices"
	"sync"
	"time"

	"github.com/philipsahli/fullharness/internal/classify"
	"github.com/philipsahli/fullharness/internal/session"
	"github.com/philipsahli/fullharness/internal/tracker"
)

// Project is a Project with Autopilot on.
type Project struct {
	Path  string
	Agent string // the Agent Autopilot starts
}

// Start is a new Session for one step.
type Start struct {
	Project string
	Agent   string
	Skill   string
	Ref     string // how the skill's prompt names the Spec or Ticket
	// Branch is the Ticket's branch: the Session runs in its Worktree,
	// which is created if it doesn't exist yet. Empty (to-tickets, retro,
	// a Spec's revision) runs it in the Feature's own Worktree on GitHub,
	// or in the main tree on the local tracker (ADR-0020).
	Branch string
	Link   tracker.Link
	// Note is the user's review note, sent with the skill's prompt: a
	// Spec's revision after Reject (ADR-0014). Empty for every other step.
	Note string
	// Resume: the step resumes a Branch with no Session (ADR-0017). The
	// prompt asks the Agent to continue from the commits already on
	// Branch, and the Session starts through the one path that takes a
	// branch and a prompt, as Ask the Agent to fix does (#563).
	Resume bool
}

// BranchState is how a local branch stands, read just now.
type BranchState struct {
	Head string // the commit the branch points at
	// Worktree is the folder of the Worktree it is checked out in, "" when
	// it has none; Agent marks an Agent worktree.
	Worktree string
	Agent    bool
}

// NoSession is a Ticket's Branch with no Session (GLOSSARY.md, ADR-0017):
// its branch has commits that are not merged, no open PR uses it, and no
// live Session runs in its Worktree or on the Ticket.
type NoSession struct {
	Feature string
	Ticket  string
	Ref     string // how the skill's prompt names the Ticket
	Branch  string
	Head    string
	// Agent: the branch is checked out in an Agent worktree, where fh never
	// starts a Session, so Autopilot never resumes it.
	Agent bool
}

// Sessions is what Autopilot reads of fh's Sessions.
type Sessions interface {
	List() []session.Summary
	Get(id string) (session.Detail, error)
}

// Deps is what the Runner needs from the rest of fh.
type Deps struct {
	Projects func() []Project
	// TurnLimit is how many Autopilot turns project runs at once, read on
	// each look once the look before it is over, so a setting the user
	// lowered meanwhile counts. Nil means 1.
	TurnLimit func(project string) int
	// MaxTurns is how many Autopilot turns run at once across all Projects:
	// max_turns in config.toml (ADR-0020). Below 1 there is no cap.
	MaxTurns int
	// Board returns a Project's Features with Stages derived; refresh
	// skips the tracker cache. ok is false when the tracker can't be read.
	Board    func(project string, refresh bool) (features []tracker.Feature, ok bool)
	Sessions Sessions
	// Start starts a Session and returns its ID.
	Start func(Start) (string, error)
	// FollowUp sends skill on ref to a running Session as its next turn: a
	// Queued message when the Agent is still busy (#93). note is as in
	// Start.Note.
	FollowUp func(id, skill, ref, note string) error
	// FeatureWorktree is the folder a turn of feature with no Ticket
	// branch runs in: the Feature's own Worktree, or the main tree on the
	// local tracker. It is "" when that Worktree doesn't exist yet. Nil
	// means every such turn starts a new Session.
	FeatureWorktree func(project, feature string) string
	// ScreenReview reports whether Ticket t's PR, which Autopilot reviewed
	// done, stops at Screenshot review (ADR-0014); ok is false when it
	// can't tell yet. Nil means no PR ever does.
	ScreenReview func(project string, t tracker.Ticket) (stops, ok bool)
	Classify     func(context.Context, classify.Input) classify.Result
	// UpdateBranch runs Update branch on PR pr of feature's Ticket ticket
	// if the PR is Autopilot's own and, read again now, still only behind
	// main: Open, not a Draft, its checks passed, no conflict (ADR-0016).
	// updated is false when it left the PR alone. Nil means Autopilot
	// updates no branch.
	UpdateBranch func(project, feature, ticket string, pr int) (updated bool, err error)
	// Conflict reads PR pr of feature's Ticket ticket again and says how
	// it stands to main, if the PR is Autopilot's own (ADR-0016). Nil
	// means Autopilot fixes no conflict.
	Conflict func(project, feature, ticket string, pr int) (ConflictState, error)
	// FixConflict sends the rebase turn for that PR to its Session, or to
	// a new one in its Worktree, and returns the Session. It takes what
	// Conflict takes, though fh's needs only the Project and the PR.
	FixConflict func(project, feature, ticket string, pr int) (session string, err error)
	// Branch reads a local branch of project: its head and the Worktree it
	// is checked out in. ok is false when it can't be read. Nil means
	// Autopilot resumes no branch.
	Branch func(project, branch string) (st BranchState, ok bool)
	// Paused, if set, reports whether Autopilot must start no turn right
	// now: fh is updating and restarts in a moment, which would cut the
	// turn. Turn ends are still classified and recorded; the next look
	// after the pause takes the step.
	Paused func() bool
	// Load and Save keep the Runner's record in fh's local state, so it
	// survives a restart.
	Load func(*Record) error
	Save func(Record) error
	// Changed, if set, runs after the history changed, with the Runner's
	// lock held: it must not block or call back into the Runner.
	Changed func()
	Log     *slog.Logger
}

// Step names one step: a skill on a Feature, or on one of its Tickets.
type Step struct {
	Project string `json:"project"`
	Feature string `json:"feature"`
	Ticket  string `json:"ticket,omitempty"`
	Skill   string `json:"skill"`
	// Round is the Rework round a review or rework turn belongs to: 0 for
	// a Ticket's first review, then 1 to MaxReworkRounds (#113).
	Round int `json:"round,omitempty"`
	// Resume is the head commit of the Branch with no Session a resume
	// started from (ADR-0017); empty for every other step. Each head is a
	// step of its own, so Autopilot resumes once per head commit.
	Resume string `json:"resume,omitempty"`
}

// ConflictState is how one of Autopilot's own PRs stands to main, read
// from gh just now.
type ConflictState int

const (
	// ConflictSkip: not Autopilot's PR, GitHub doesn't know yet (UNKNOWN,
	// for a moment after each push), or the Agent works on the user's Ask
	// the Agent to fix. Autopilot looks again later.
	ConflictSkip ConflictState = iota
	// ConflictGone: the PR doesn't conflict, or is no longer Open.
	ConflictGone
	// ConflictStays: the PR conflicts with main.
	ConflictStays
)

// Action is one step Autopilot took.
type Action struct {
	Step
	Time    time.Time `json:"time"`
	Session string    `json:"session"`
	// Verdict is how the Session's last turn ended (empty: it hasn't
	// ended yet); anything but done holds its Feature at a Stop point.
	Verdict classify.Verdict `json:"verdict,omitempty"`
	// VerdictAt is when that turn ended, so a slow verdict on an older
	// turn never replaces a newer one.
	VerdictAt time.Time `json:"verdictAt,omitzero"`
}

// Record is every Action, oldest first, and the history the Loop view
// (#114) will draw (#112).
type Record struct {
	Actions []Action `json:"actions"`
	History []Event  `json:"history,omitempty"`
	// Revisions are the user's notes waiting for their turn, oldest first:
	// a Spec they rejected, or a PR they asked to change at Screenshot
	// review. A revision starts once its Feature isn't held and a turn slot
	// is free, so a Feature never has two Autopilot turns at once.
	Revisions []Revision `json:"revisions,omitempty"`
	// Conflicts are the PRs Autopilot asked its Agent to rebase and that
	// haven't been read as free of conflicts since.
	Conflicts []ConflictTries `json:"conflicts,omitempty"`
}

// ConflictTries counts the rebase turns Autopilot sent for one PR's
// conflict with main. It goes once the PR no longer conflicts, so a later
// conflict of the same PR gets its own tries.
type ConflictTries struct {
	Project string `json:"project"`
	Feature string `json:"feature"`
	Ticket  string `json:"ticket"`
	PR      int    `json:"pr"`
	Tries   int    `json:"tries"`
}

// Revision is a turn the user asked for with a Note: its Step runs
// SkillRevise on a rejected Spec, or SkillFix on a Ticket whose screens
// the user asked to change. Ref names the Spec or Ticket, Branch is the
// Ticket's (empty for a Spec).
type Revision struct {
	Step
	Ref    string `json:"ref"`
	Branch string `json:"branch,omitempty"`
	Note   string `json:"note"`
}

// SkillRevise is the skill that revises a rejected Spec.
const SkillRevise = "to-spec"

// SkillConflictFix is the step of a rebase turn: not a skill the Agent
// has, but the turn "Rebase onto main and resolve the conflicts" in the
// Session of Autopilot's own PR (ADR-0016). Its Round counts the Ticket's
// rebase turns, so each is a step of its own.
const SkillConflictFix = "fix-conflicts"

// MaxConflictFixes is how many rebase turns Autopilot sends for one
// conflict before the PR that still conflicts is a Stop point.
const MaxConflictFixes = 2

// SkillFix is the skill that changes a Ticket's screens after Request
// changes at Screenshot review (#227).
const SkillFix = "implement"

// EventKind says what Autopilot did.
type EventKind string

const (
	KindSkill      EventKind = "skill"      // a skill started, in a new Session or as a follow-up turn
	KindClassified EventKind = "classified" // the turn-end classifier decided how a turn ended
	KindStop       EventKind = "stop"       // Autopilot reached a Stop point and waits for the user
	KindFailed     EventKind = "failed"     // a skill didn't start: the Session or follow-up turn failed; Autopilot retries
	KindUser       EventKind = "user"       // the user acted at a Stop point; Answer says how (ADR-0014)
	// KindUpdateBranch: Autopilot ran Update branch on its own PR, which
	// was only behind main (ADR-0016). It is no step: its Skill is empty,
	// and the Stop point its Ticket waits at still waits. Whoever reads a
	// Feature's or Ticket's latest event skips it (Event.AsideFromSteps).
	KindUpdateBranch EventKind = "update-branch"
)

// What the user did at a Stop point (KindUser).
const (
	AnswerApprove   = "approve"    // Approve spec: the Spec is ready-for-agent
	AnswerLooksGood = "looks-good" // Screenshot review: the screens are right
	AnswerReject    = "reject"     // Approve spec: the Spec goes back for a revision with the user's note
	// Screenshot review: the PR goes back to its Session with the user's note.
	AnswerRequestChanges = "request-changes"
	// Conflicts with main: the user clicked Ask the Agent to fix.
	AnswerAskFix = "ask-fix"
	// Roadmap candidates (#702): the user moved the one candidate the
	// event names to Now (Accept), or turned the whole list down (Dismiss).
	AnswerAccept  = "accept"
	AnswerDismiss = "dismiss"
	// AnswerLeftNow: the user moved the one Feature the event names out of
	// Now with fh, so it is no Roadmap candidate for LeftNowWait.
	AnswerLeftNow = "left-now"
)

// Stop point reasons besides a turn-end verdict (asking, stuck, unsure,
// changes).
const (
	ReasonSpecApproval = "spec-approval"     // an unapproved Spec in Now
	ReasonScreenshot   = "screenshot-review" // a reviewed PR that changes a screen waits for the user's look
	ReasonMerge        = "merge"             // a reviewed Ticket's PR waits for the user's merge
	ReasonExited       = "exited"            // the Session exited before its turn ended
	// ReasonRework is Stuck after rework: the review still found problems
	// after MaxReworkRounds Rework rounds (#113).
	ReasonRework = "stuck-after-rework"
	// ReasonConflicts: Autopilot's own PR still conflicts with main after
	// MaxConflictFixes rebase turns (ADR-0016).
	ReasonConflicts = "conflicts"
	// ReasonNoSession: a resume of a Branch with no Session ended with the
	// branch's head where it started, so Autopilot doesn't resume it again
	// until the head moves (ADR-0017, #563).
	ReasonNoSession = "no-session"
	// ReasonRoadmapCandidates: nothing in Now is Startable, so Autopilot
	// proposes Features to move to Now (#702). It is a Stop point of the
	// Project, not of a Feature: its events have no Feature, and it takes
	// no turn slot.
	ReasonRoadmapCandidates = "roadmap-candidates"
)

// SkillRework is the step of a Rework round: not a skill the Agent has,
// but a follow-up turn with ReworkPrompt in the Ticket's Session, after a
// review that ended changes (ADR-0009).
const SkillRework = "rework"

// MaxReworkRounds is how many Rework rounds a Ticket gets before a review
// that still finds problems is a Stop point.
const MaxReworkRounds = 2

// TurnEndNote says how a turn that builds something ends (#752). fh reads
// the last message to pick the next step: a question there, or a turn that
// ends while its checks still run, stops the Project or frees it too early.
const TurnEndNote = "Run the checks in the foreground, and end your turn only when every command you started has finished. " +
	"End with a short report of what you did, not with a question. Ask only when you can't finish without the answer."

// ReworkPrompt is a Rework round's follow-up turn on the Ticket ref: the
// review's findings are earlier in the same Session.
func ReworkPrompt(ref string) string {
	return "Fix the problems the review above found in " + ref + ", then push the fixes to the PR.\n\n" + TurnEndNote
}

// Event is one entry in a Feature's history: its Step is the skill it
// concerns. Fields that don't apply to its Kind are empty.
type Event struct {
	Step
	Kind EventKind `json:"kind"`
	// Time is when it happened; for KindClassified, when the turn ended.
	// The classifier answers later, so order by position, not by Time.
	Time    time.Time `json:"time"`
	Session string    `json:"session,omitempty"`
	// Verdict and By are a classified turn end: the verdict and the rule
	// or Provider that gave it.
	Verdict classify.Verdict `json:"verdict,omitempty"`
	By      string           `json:"by,omitempty"`
	// Reason is why Autopilot stopped: a verdict, or one of the Reason
	// constants.
	Reason string `json:"reason,omitempty"`
	// Error is why a skill didn't start (KindFailed): the first try's
	// error; fh.log has every retry.
	Error string `json:"error,omitempty"`
	// Answer is what the user did at a Stop point (KindUser): one of the
	// Answer constants. By stays the classifier's: it never names the user.
	Answer string `json:"answer,omitempty"`
	// PR is the PR whose branch Autopilot updated (KindUpdateBranch), or
	// whose conflict a Stop point or a failed rebase turn is about.
	PR int `json:"pr,omitempty"`
	// Candidates are the Features of a Roadmap candidates event, in its
	// order: the list a Stop point recorded or the user dismissed, the one
	// the user accepted, or the one the user moved out of Now.
	Candidates []string `json:"candidates,omitempty"`
}

// AsideFromSteps reports whether e happened next to the Feature's steps
// without moving them: a Stop point recorded before e still waits after
// it, and a turn started before e still runs.
func (e Event) AsideFromSteps() bool { return e.Kind == KindUpdateBranch }

// OfProject reports whether e is about the whole Project, not one of its
// Features: a Roadmap candidates event, or a Feature moved out of Now
// (#702). It has no Feature, and no Feature's history counts it.
func (e Event) OfProject() bool { return e.Feature == "" }

// FeatureHistory is one Feature's Events, oldest first.
type FeatureHistory struct {
	Project string  `json:"project"`
	Feature string  `json:"feature"`
	Events  []Event `json:"events"`
}

// History returns the history of every Feature in project ("" for every
// Project), in the order each Feature first appeared.
func (r *Runner) History(project string) []FeatureHistory {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := []FeatureHistory{}
	index := map[[2]string]int{}
	for _, e := range r.rec.History {
		if project != "" && e.Project != project {
			continue
		}
		k := [2]string{e.Project, e.Feature}
		i, ok := index[k]
		if !ok {
			i = len(out)
			index[k] = i
			out = append(out, FeatureHistory{Project: e.Project, Feature: e.Feature})
		}
		out[i].Events = append(out[i].Events, e)
	}
	return out
}

// Actions returns every Action Autopilot took in project, oldest first:
// with History, the record the Autopilot decision reads (Decide).
func (r *Runner) Actions(project string) []Action {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := []Action{}
	for _, a := range r.rec.Actions {
		if a.Project == project {
			out = append(out, a)
		}
	}
	return out
}

// Runner is Autopilot.
type Runner struct {
	d Deps

	// machine makes reading the Sessions and counting the turns of all
	// Projects one step (reserve), against a start that is recorded in
	// between: its new Session would be missing from the list, and its turn
	// from the count. Taken before mu, never during a start.
	machine sync.Mutex

	mu       sync.Mutex // guards the fields below
	rec      Record
	stepping map[string]*sync.Mutex // Project → held while it steps
	// held: what keeps the Project's latest look from starting a turn: what
	// it found, and the turns it started itself. Absent: no look yet.
	held map[string]hold
	// looking: the events the running look at a Project recorded so far,
	// for its Look. Absent: no look at it runs.
	looking map[string][]Event
	// ending: Session → its turn ends that TurnEnding noted and TurnEnded
	// hasn't recorded yet.
	ending map[string]int
	// starting is the turns whose start runs right now, in all Projects:
	// each has its place under MaxTurns but no Action yet.
	starting int
	// capped: the Projects whose latest look had a turn to start and found
	// no place under MaxTurns.
	capped map[string]bool
	// gaveBack: the Projects whose latest look gave a place back, because
	// the start it was for failed.
	gaveBack map[string]bool
}

// hold is what keeps Autopilot from starting a turn: a Feature's own turn
// that runs or waits at a Stop point, or no free turn slot.
type hold struct {
	by   map[string]Step // Feature → the step that holds it
	free int             // turn slots not in use; below 1 there is none
}

// Look is one look at a Project (GLOSSARY.md): the Autopilot decision it
// made from what it just read, and what it did on it.
type Look struct {
	Decision
	// Did is the events the look recorded, in order: a skill it started
	// (KindSkill), a Stop point (KindStop), a skill that didn't start
	// (KindFailed), a branch it updated (KindUpdateBranch). Empty: it did
	// nothing.
	Did []Event
}

// New returns a Runner with its record loaded.
func New(d Deps) (*Runner, error) {
	r := &Runner{d: d, stepping: map[string]*sync.Mutex{}, held: map[string]hold{}, looking: map[string][]Event{}, ending: map[string]int{},
		capped: map[string]bool{}, gaveBack: map[string]bool{}}
	if err := d.Load(&r.rec); err != nil {
		return nil, err
	}
	return r, nil
}

// Run looks at every Project with Autopilot on each interval, until ctx
// ends.
func (r *Runner) Run(ctx context.Context, interval time.Duration) {
	t := time.NewTicker(interval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			for _, p := range r.d.Projects() {
				r.Step(p, false)
			}
		}
	}
}

// TurnEnding notes at once that a turn of Session id ended; fh calls it
// while the Session still shows the turn as Working (session.Config's
// TurnEnding), so a look never reads the Session idle without this mark.
// TurnEnded follows and classifies the turn in its own goroutine. Until
// TurnEnded records the verdict, the Ticket of id's latest Action is not
// at rest (ticketAtRest): a turn the user started there has no Action of
// its own, so that Action still carries the verdict of the turn before,
// and a look in between would act on it (#654). Only the runner's own
// acts read this, not Decide: the decision has no rule for a turn whose
// verdict is pending (ADR 0030).
func (r *Runner) TurnEnding(id string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.ending[id]++
}

// turnRecorded undoes one TurnEnding of Session id. The caller holds r.mu.
func (r *Runner) turnRecorded(id string) {
	if r.ending[id] <= 1 {
		delete(r.ending, id) // also when TurnEnding wasn't called
		return
	}
	r.ending[id]--
}

// TurnEnded classifies a turn of an Autopilot Session that ended at at, and
// steps its Project at once whatever the verdict: the turn slot is free.
// Then it steps the other Projects that wait for the cap (stepCapped).
// Any verdict but done is a Stop point, or a Rework round after a review:
// a Stop point holds the turn's Feature until the user's answer ends
// another turn, and the other Features go on (ADR-0020). Once ctx ends
// (fh is closing) it records nothing: the verdict would be about fh
// quitting, not about the turn.
func (r *Runner) TurnEnded(ctx context.Context, e session.TurnEnd, at time.Time) {
	recorded := false
	defer func() {
		if !recorded {
			r.mu.Lock()
			r.turnRecorded(e.Session)
			r.mu.Unlock()
		}
	}()
	d, err := r.d.Sessions.Get(e.Session)
	if err != nil || !d.Autopilot {
		return
	}
	in := classify.Input{Session: e.Session, StopReason: e.StopReason,
		PendingPermission: d.Waiting == session.WaitingPermission, Message: lastAgentMessage(d.Transcript)}
	if e.Err != nil {
		in.Err = e.Err.Error()
	}
	res := r.d.Classify(ctx, in)
	verdict := res.Verdict
	if ctx.Err() != nil {
		return
	}

	r.mu.Lock()
	// Under the lock that records the verdict, so no look sees the
	// Ticket at rest on the verdict before it.
	r.turnRecorded(e.Session)
	recorded = true
	if i := r.lastActionOf(e.Session); i >= 0 && !r.rec.Actions[i].VerdictAt.After(at) {
		a := &r.rec.Actions[i]
		a.Verdict, a.VerdictAt = verdict, at
		// A stale verdict is dropped here and from the history alike, so
		// the history shows only the turn ends Autopilot acted on.
		ev := Event{Step: a.Step, Time: at.UTC(), Session: e.Session}
		classified := ev
		classified.Kind, classified.Verdict, classified.By = KindClassified, verdict, res.By
		r.rec.History = append(r.rec.History, classified)
		// A failed review goes on to a Rework round, or to Stuck after
		// rework, which Step records.
		if res.StopPoint() && !reviewFailed(*a) {
			stop := ev
			stop.Kind, stop.Reason = KindStop, string(verdict)
			r.rec.History = append(r.rec.History, stop)
		}
		r.save()
	}
	r.mu.Unlock()
	for _, p := range r.d.Projects() {
		if p.Path == d.Project {
			r.look(p, true)
		}
	}
	r.stepCapped(d.Project)
}

// TurnFreed steps the Projects that wait for the cap across Projects. fh
// calls it when an Autopilot Session exited or was closed: a turn that ran
// in it has no turn end, so TurnEnded doesn't come.
func (r *Runner) TurnFreed() { r.stepCapped("") }

// stepCapped looks at each Project with Autopilot on that has a turn
// waiting for the cap (capped), in the order of Projects, while a turn is
// free. It looks at each once, and not at but, which the caller just looked
// at: Projects whose starts keep failing would else step each other for
// ever. It holds no Project's lock between two looks, so two callers can't
// deadlock.
func (r *Runner) stepCapped(but string) {
	looked := map[string]bool{but: true}
	for !r.full() {
		// Read again after each look: it may have refused another Project.
		projects := r.d.Projects()
		r.mu.Lock()
		i := slices.IndexFunc(projects, func(p Project) bool { return r.capped[p.Path] && !looked[p.Path] })
		r.mu.Unlock()
		if i < 0 {
			return
		}
		looked[projects[i].Path] = true
		r.look(projects[i], false)
	}
}

// full reports whether the turns of all Projects, with those that start
// right now, reach MaxTurns.
func (r *Runner) full() bool {
	if r.d.MaxTurns < 1 {
		return false
	}
	r.machine.Lock()
	defer r.machine.Unlock()
	sessions := r.d.Sessions.List()
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.fullIn(sessions)
}

// fullIn is full on sessions. The caller holds r.machine, since before it
// read sessions, and r.mu.
func (r *Runner) fullIn(sessions []session.Summary) bool {
	return r.d.MaxTurns > 0 && RunningTurns(r.rec.Actions, sessions)+r.starting >= r.d.MaxTurns
}

// reserve takes a place under the cap across Projects for a turn the
// running look at project is about to start, and reports whether it did.
// The place is taken before the start, not when it is recorded, so two
// Projects that step at once can't both take the last one. record turns it
// into the turn's own; unreserve gives it back when the start failed.
//
// Once a look was refused it starts nothing more, also when a turn ends
// meanwhile: that turn's end steps the Project again (stepCapped), and the
// lowest issue number goes first.
func (r *Runner) reserve(project string) bool {
	r.machine.Lock()
	defer r.machine.Unlock()
	sessions := r.d.Sessions.List()
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.capped[project] || r.fullIn(sessions) {
		r.capped[project] = true
		return false
	}
	r.starting++
	return true
}

// unreserve gives the place of reserve back: the start of project's turn
// failed.
func (r *Runner) unreserve(project string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.starting--
	r.gaveBack[project] = true
}

// waitsForCap reports whether the latest look at project had a turn to
// start and found no place under the cap.
func (r *Runner) waitsForCap(project string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.capped[project]
}

// Step looks at p once and returns the Look: it makes the Autopilot
// decision (Decide) on what it reads now, and starts turns in p until every
// turn slot is in use or no Feature has one to start: first the revisions
// the user asked for, then the next step of each Feature in Now, in board
// order, then the rebase turns. It skips a Feature whose own turn runs or
// waits at a Stop point, also one it started itself in this look: what it
// read of that Feature is out of date by then. It starts none either once
// the turns of all Projects reach the cap. refresh
// re-reads the tracker past its cache, after a Session changed it. A look
// while fh is paused does nothing and returns an empty Look.
//
// A start that failed gives its place under the cap back, so Step then
// steps the other Projects that wait for one.
func (r *Runner) Step(p Project, refresh bool) Look {
	look, gaveBack := r.look(p, refresh)
	if gaveBack {
		r.stepCapped(p.Path)
	}
	return look
}

// look is Step without the other Projects. gaveBack reports whether a start
// failed and gave its place under the cap back.
func (r *Runner) look(p Project, refresh bool) (look Look, gaveBack bool) {
	unlock := r.lockProject(p.Path)
	defer unlock()
	if r.d.Paused != nil && r.d.Paused() {
		return Look{}, false
	}
	r.mu.Lock()
	r.looking[p.Path] = []Event{}
	delete(r.capped, p.Path)
	delete(r.gaveBack, p.Path)
	r.mu.Unlock()
	// Runs after updateBranches, so its update events are in the Look.
	defer func() {
		r.mu.Lock()
		look.Did, gaveBack = r.looking[p.Path], r.gaveBack[p.Path]
		delete(r.looking, p.Path)
		r.mu.Unlock()
	}()
	// Read on every look, also while a turn runs: the decision's statuses
	// need it. Through the board cache unless refresh.
	features, ok := r.d.Board(p.Path, refresh)
	// Last, so a Ticket whose next turn this look starts keeps its branch.
	defer r.updateBranches(p, features, ok)

	s := r.snapshot(p.Path, features, ok)
	if ok {
		for _, f := range features {
			if f.Roadmap == tracker.RoadmapNow {
				s.NoSession = append(s.NoSession, r.NoSessions(p.Path, f, s.Sessions)...)
			}
		}
	}
	look.Decision = Decide(s)
	held := map[string]Step{}
	for _, t := range look.FeatureTurns {
		held[t.Step.Feature] = t.Step
		if t.Reason == ReasonExited {
			// No turn end will come for this Session, so the history shows
			// the wait here.
			r.recordUnlessRepeated(Event{Step: t.Step, Kind: KindStop, Session: t.Session, Reason: ReasonExited})
		}
	}
	free := s.limit() - len(look.Turns)
	r.setHeld(p.Path, hold{by: held, free: free})
	r.revise(p)
	if !ok {
		return look, gaveBack
	}
	stepFeatures := func() {
		for _, f := range features {
			if f.Roadmap == tracker.RoadmapNow && r.mayStart(p.Path, f.ID) {
				r.stepFeature(p, f, s.Sessions, s.NoSession)
			}
		}
	}
	stepFeatures()
	// Last: a Ticket's skills come before the rebase of its PR, so the
	// review of a PR is never started on top of a rebase turn.
	if r.fixConflicts(p, features) {
		// A PR whose conflict is gone is back at its Stop point at Review
		// in this look, not at the next one.
		stepFeatures()
	}
	if r.freeSlots(p.Path) != free || free < 1 || r.waitsForCap(p.Path) {
		return look, gaveBack
	}
	// This look starts no turn, and none waits for the cap: the idle path
	// (#701). Building comes first, so it runs only here.
	r.recordCandidates(p.Path, look.Decision)
	return look, gaveBack
}

// recordCandidates records the Roadmap candidates Stop point d asks to
// record (#702), unless the user dismissed that list since d's snapshot.
// It is the Project's, so it has no Feature, and it takes no turn slot.
func (r *Runner) recordCandidates(project string, d Decision) {
	if !d.RecordCandidates {
		return
	}
	ids := CandidateIDs(d.Candidates)
	r.mu.Lock()
	defer r.mu.Unlock()
	if same, _ := CandidatesState(r.rec.History, project, ids); same {
		return
	}
	e := Event{Step: Step{Project: project}, Kind: KindStop, Time: time.Now().UTC(), Reason: ReasonRoadmapCandidates, Candidates: ids}
	r.rec.History = append(r.rec.History, e)
	r.did(e)
	r.save()
}

// Candidates is the Roadmap candidates list project waits at on the board
// features (with Stages derived), nil when it waits at none: the
// Features Accept may move to Now. It reads only.
func (r *Runner) Candidates(project string, features []tracker.Feature) []Candidate {
	for _, st := range Decide(r.snapshot(project, features, true)).Statuses {
		if st.OfProject() && st.Reason == ReasonRoadmapCandidates {
			return st.Candidates
		}
	}
	return nil
}

// LeftNow records that the user moved Feature feature of project out of
// Now with fh, so it is no Roadmap candidate for LeftNowWait (#702).
func (r *Runner) LeftNow(project, feature string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.rec.History = append(r.rec.History, Event{Step: Step{Project: project}, Kind: KindUser, Time: time.Now().UTC(),
		Answer: AnswerLeftNow, Candidates: []string{feature}})
	r.save()
}

// AnsweredCandidates records what the user did at the Roadmap candidates
// Stop point of project (#702): AnswerAccept with the one Feature the
// caller moved to Now, or AnswerDismiss with the list the user turned
// down, which the decision then keeps away until the board makes another.
func (r *Runner) AnsweredCandidates(project, answer string, features []string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.rec.History = append(r.rec.History, Event{Step: Step{Project: project}, Kind: KindUser, Time: time.Now().UTC(),
		Reason: ReasonRoadmapCandidates, Answer: answer, Candidates: features})
	r.save()
}

// snapshot is project's Autopilot snapshot on the board features (ok
// false: it can't be read), with its record and Sessions as they are now.
// It leaves NoSession, which reads git, to the caller. On is true: the
// runner looks only at Projects with Autopilot on, and the turn slots
// don't depend on the switch.
func (r *Runner) snapshot(project string, features []tracker.Feature, ok bool) Snapshot {
	s := Snapshot{Project: project, On: true, Board: features, NoBoard: !ok, MaxTurns: r.d.MaxTurns, Now: time.Now().UTC()}
	if r.d.TurnLimit != nil {
		s.TurnLimit = r.d.TurnLimit(project)
	}
	// Both records under one lock, not through Runner.Actions and
	// Runner.History, so no turn end lands between the two reads.
	r.mu.Lock()
	all := slices.Clone(r.rec.Actions)
	for _, a := range all {
		if a.Project == project {
			s.Actions = append(s.Actions, a)
		}
	}
	for _, e := range r.rec.History {
		if e.Project == project {
			s.History = append(s.History, e)
		}
	}
	r.mu.Unlock()
	s.Sessions = r.d.Sessions.List()
	s.MachineTurns = RunningTurns(all, s.Sessions)
	return s
}

// MachineTurns is how many Autopilot turns run in all Projects right now
// (RunningTurns), and most the cap on them, for the Autopilot status. A
// start under way isn't one yet: it counts once it is recorded, which
// Changed tells.
func (r *Runner) MachineTurns() (running, most int) {
	r.mu.Lock()
	actions := slices.Clone(r.rec.Actions)
	r.mu.Unlock()
	// The Sessions after the record, so each recorded turn's Session is in
	// the list unless it is gone.
	return RunningTurns(actions, r.d.Sessions.List()), r.d.MaxTurns
}

func (r *Runner) lockProject(path string) (unlock func()) {
	r.mu.Lock()
	m, ok := r.stepping[path]
	if !ok {
		m = &sync.Mutex{}
		r.stepping[path] = m
	}
	r.mu.Unlock()
	m.Lock()
	return m.Unlock
}

// stepFeature takes f's next step, if Autopilot has one. Merging a PR and
// closing a Spec are the user's (ADR-0008), so a Feature at Review waits
// for them. noSession is the Project's Branches with no Session
// (NoSessions) the look read.
func (r *Runner) stepFeature(p Project, f tracker.Feature, sessions []session.Summary, noSession []NoSession) {
	if f.Closed {
		// Retro only on a Feature Autopilot worked on: turning Autopilot on
		// mustn't start a retro of every Feature shipped before.
		if s := tracker.FeatureStep(tracker.StageShipped); s != nil && r.worked(p.Path, f.ID) {
			r.featureTurn(p, Step{Project: p.Path, Feature: f.ID, Skill: s.Skill}, f.Ref, sessions)
		}
		return
	}
	if f.Stage == tracker.StageSpec {
		// An unapproved Spec is the Spec approval Stop point.
		s := tracker.FeatureStep(tracker.StageSpec)
		if s != nil && f.Approved {
			r.featureTurn(p, Step{Project: p.Path, Feature: f.ID, Skill: s.Skill}, f.Ref, sessions)
		} else if s != nil {
			r.recordUnlessRepeated(Event{Step: Step{Project: p.Path, Feature: f.ID, Skill: s.Skill}, Kind: KindStop, Reason: ReasonSpecApproval})
		}
		return
	}
	// A Branch with no Session is resumed before any Startable Ticket
	// starts: Autopilot finishes started work before it starts new work
	// (ADR-0017). Everything else keeps its order.
	looked := false
	resume := func() bool {
		if looked {
			return false
		}
		looked = true
		return r.resume(p, f, noSession)
	}
	for _, t := range f.Tickets {
		if t.Next == nil {
			continue
		}
		step := Step{Project: p.Path, Feature: f.ID, Ticket: t.Number, Skill: t.Next.Skill}
		switch {
		case t.Startable:
			if resume() || r.start(p, step, t.Ref, t.Branch) {
				return
			}
		case t.Stage == tracker.StageReview:
			if r.review(p, step, t, sessions) {
				return
			}
		}
	}
	resume()
}

// resume starts the resume of f's first Branch with no Session among
// noSession, unless it is in an Agent worktree, and reports whether it
// did. A branch resumed at its head already is not resumed again: that
// resume made no progress, so the Ticket waits at a Stop point until a
// new commit moves the head.
func (r *Runner) resume(p Project, f tracker.Feature, noSession []NoSession) bool {
	for _, b := range noSession {
		if b.Feature != f.ID || b.Agent {
			continue
		}
		step := resumeStep(p.Path, b)
		if r.took(step) {
			r.recordUnlessRepeated(Event{Step: step, Kind: KindStop, Reason: ReasonNoSession})
			continue
		}
		if !r.reserve(p.Path) {
			return false
		}
		id, err := r.d.Start(Start{Project: p.Path, Agent: p.Agent, Skill: step.Skill, Ref: b.Ref, Branch: b.Branch,
			Link: tracker.Link{Feature: f.ID, Ticket: b.Ticket}, Resume: true})
		if err != nil {
			r.unreserve(p.Path)
			// The next look tries again.
			r.d.Log.Error("autopilot resume failed", "project", p.Path, "feature", f.ID, "ticket", b.Ticket, "branch", b.Branch, "err", err)
			r.recordUnlessRepeated(Event{Step: step, Kind: KindFailed, Error: err.Error()})
			continue
		}
		r.record(step, id)
		return true
	}
	return false
}

// ResumeSkill is the skill a resume runs: the one that implements a
// Ticket at Implementing. The Inbox's Resume runs it too (#564).
func ResumeSkill() string {
	if s := tracker.TicketStep(tracker.StageImplementing); s != nil {
		return s.Skill
	}
	return ""
}

// resumeStep is the step of a resume of b at its head: one per head
// commit.
func resumeStep(project string, b NoSession) Step {
	return Step{Project: project, Feature: b.Feature, Ticket: b.Ticket, Skill: ResumeSkill(), Resume: b.Head}
}

// Resumed reports whether Autopilot has resumed b at its head already, so
// it won't resume it again until a new commit moves the head. The Inbox
// offers Resume for such a branch (#564). It only reads.
func (r *Runner) Resumed(project string, b NoSession) bool {
	return r.took(resumeStep(project, b))
}

// NoSessions are the Branches with no Session of Feature f, in its Ticket
// order: an open Ticket at Implementing with a branch that is ahead and
// not merged (tracker.Ticket.AheadBranch, by worktree.IsMerged), so no
// open PR uses it, and no live Session in the branch's Worktree or linked
// to the Ticket. Step resumes them and the Autopilot status names them
// from this one check, so the two can't disagree. It reads git, not the
// network.
func (r *Runner) NoSessions(project string, f tracker.Feature, sessions []session.Summary) []NoSession {
	if r.d.Branch == nil || f.Closed {
		return nil
	}
	var out []NoSession
	for _, t := range f.Tickets {
		if t.Closed || t.Stage != tracker.StageImplementing || t.AheadBranch == "" {
			continue
		}
		if slices.ContainsFunc(sessions, func(s session.Summary) bool {
			return s.Project == project && s.State != session.Exited && s.Link != nil && s.Link.Feature == f.ID &&
				(s.Link.AllTickets || s.Link.Ticket == t.Number)
		}) {
			continue // someone works on the Ticket
		}
		st, ok := r.d.Branch(project, t.AheadBranch)
		if !ok {
			continue
		}
		if st.Worktree != "" && slices.ContainsFunc(sessions, func(s session.Summary) bool {
			return s.Worktree == st.Worktree && s.State != session.Exited
		}) {
			continue
		}
		out = append(out, NoSession{Feature: f.ID, Ticket: t.Number, Ref: t.Ref, Branch: t.AheadBranch, Head: st.Head, Agent: st.Agent})
	}
	return out
}

// start starts step in a new Session unless Autopilot took it already.
func (r *Runner) start(p Project, step Step, ref, branch string) bool {
	if r.took(step) || !r.reserve(p.Path) {
		return false
	}
	id, err := r.d.Start(Start{Project: p.Path, Agent: p.Agent, Skill: step.Skill, Ref: ref, Branch: branch,
		Link: tracker.Link{Feature: step.Feature, Ticket: step.Ticket}})
	if err != nil {
		r.unreserve(p.Path)
		// The next look tries again.
		r.d.Log.Error("autopilot start failed", "project", p.Path, "feature", step.Feature, "ticket", step.Ticket, "skill", step.Skill, "err", err)
		r.recordUnlessRepeated(Event{Step: step, Kind: KindFailed, Error: err.Error()})
		return false
	}
	r.record(step, id)
	return true
}

// followUp sends step to Session id as its next turn, and reports whether
// it did.
func (r *Runner) followUp(step Step, id, ref string) bool {
	if !r.reserve(step.Project) {
		return false
	}
	if err := r.d.FollowUp(id, step.Skill, ref, ""); err != nil {
		r.unreserve(step.Project)
		// The next look tries again.
		r.d.Log.Error("autopilot follow-up failed", "project", step.Project, "session", id, "skill", step.Skill, "err", err)
		r.recordUnlessRepeated(Event{Step: step, Kind: KindFailed, Session: id, Error: err.Error()})
		return false
	}
	r.record(step, id)
	return true
}

// featureTurn takes step, a step of the whole Feature, unless Autopilot
// took it already. A Worktree has one live Session at most, so while the
// Feature's own Autopilot Session is live in the Feature's Worktree, step
// is its next turn, once it is at rest (#362).
// Else step starts a new Session. That start fails while a Session
// Autopilot ran no step of this Feature in is live there: that one is the
// user's, or another Feature's in the main tree, and never gets the skill.
// sessions is what the look read.
func (r *Runner) featureTurn(p Project, step Step, ref string, sessions []session.Summary) {
	if r.took(step) {
		return
	}
	wt := ""
	if r.d.FeatureWorktree != nil {
		wt = r.d.FeatureWorktree(p.Path, step.Feature)
	}
	i := slices.IndexFunc(sessions, func(s session.Summary) bool {
		return wt != "" && s.Worktree == wt && s.State != session.Exited
	})
	if i < 0 {
		r.start(p, step, ref, "")
		return
	}
	s := sessions[i]
	r.mu.Lock()
	// Read after the Session, as in ticketAtRest: a turn that ended by the
	// time the look read the Session has its mark or its verdict here.
	a := r.lastActionOf(s.ID)
	own := a >= 0 && r.rec.Actions[a].Feature == step.Feature
	rested := own && r.ending[s.ID] == 0 && r.rec.Actions[a].Verdict == classify.Done
	r.mu.Unlock()
	switch {
	case !own:
		r.start(p, step, ref, "")
	case rested && idle(s):
		r.followUp(step, s.ID, ref)
	}
	// Else the user's own turn runs there, or ended at a Stop point: a look
	// after a turn that ends done takes the step.
}

// idle reports whether no turn runs in s and it takes one now: it is Idle,
// or Waiting only because nobody has looked at its last turn's end.
func idle(s session.Summary) bool {
	return s.State == session.Idle || (s.State == session.Waiting && s.Waiting == session.WaitingTurn)
}

// review takes a Ticket's next step at Review: its first review, a Rework
// round after a review that found problems, or the review after that
// round. A review that ended done leaves the PR to the user's Screenshot
// review and merge; after MaxReworkRounds, a failed review is Stuck after rework. Each runs where
// the change was made: the next turn in the Ticket's own Autopilot
// Session, or a new Session in its Worktree once that one has exited. A
// Ticket someone started by hand is theirs.
func (r *Runner) review(p Project, step Step, t tracker.Ticket, sessions []session.Summary) bool {
	last, ok := r.lastReview(step)
	if ok {
		switch {
		case last.Skill == step.Skill && last.Verdict == classify.Done:
			// The PR waits for the user's Screenshot review if it changes
			// a screen, then for the merge. A fix the user asked for that
			// hasn't started yet answers the Stop point already.
			// Nor while its PR conflicts with main: that wait is fixConflicts'.
			if !r.revising(p.Path, step.Feature, step.Ticket) && !r.conflicting(p.Path, step.Feature, step.Ticket) {
				if reason := r.reviewedStop(p, last.Step, t); reason != "" {
					r.recordUnlessRepeated(Event{Step: last.Step, Kind: KindStop, Reason: reason})
				}
			}
			return false
		case reviewFailed(last) && last.Round >= MaxReworkRounds:
			r.recordUnlessRepeated(Event{Step: last.Step, Kind: KindStop, Session: last.Session, Reason: ReasonRework})
			return false
		case reviewFailed(last):
			step.Skill, step.Round = SkillRework, last.Round+1
		case last.Skill == SkillRework && last.Verdict == classify.Done:
			step.Round = last.Round
		default:
			return false // still running, or at a Stop point of its own
		}
	}
	if r.took(step) {
		return false
	}
	i := slices.IndexFunc(sessions, func(s session.Summary) bool {
		if step.Skill == SkillRework {
			// The failed review's own Session holds its findings, even
			// when another Session of the Ticket is open.
			return s.ID == last.Session
		}
		return s.Autopilot && s.Project == p.Path && s.Link != nil && s.Link.Feature == step.Feature && s.Link.Ticket == step.Ticket
	})
	if i < 0 {
		return false // closed: the user took the Ticket over
	}
	if s := sessions[i]; s.State != session.Exited {
		return r.followUp(step, s.ID, t.Ref)
	}
	if step.Skill == SkillRework {
		// The review's findings are in the exited Session; a new one
		// wouldn't know what to fix.
		r.recordUnlessRepeated(Event{Step: step, Kind: KindStop, Session: sessions[i].ID, Reason: ReasonExited})
		return false
	}
	return r.start(p, step, t.Ref, t.Branch)
}

// fixConflicts sends a rebase turn for each of Autopilot's own PRs that
// conflicts with main, while a turn slot is free (ADR-0016). A PR is
// Autopilot's when it belongs to a Ticket Autopilot ran a skill on, in a
// Feature in Now; Deps.Conflict checks the PR's branch and Session, and
// reads the PR again, since the board fh has may be older than the
// Agent's last push. A PR someone opened by hand always waits for the
// user's click.
//
// A rebase turn takes a turn like any step, so it starts only when a turn
// slot is free and its Feature isn't held (mayStart), and a Feature with
// two such PRs gets one at a time. A turn that ends with
// the PR still conflicting is a failed try. After MaxConflictFixes of
// them the PR waits at the Stop point ReasonConflicts, where the Inbox
// item offers Ask the Agent to fix. Once the PR no longer conflicts its
// tries are forgotten, and review puts it back at its Stop point at
// Review: gone says that this happened for some PR.
func (r *Runner) fixConflicts(p Project, features []tracker.Feature) (gone bool) {
	if r.d.Conflict == nil || r.d.FixConflict == nil || !r.workedOnTickets(p.Path) {
		return false
	}
	for _, f := range features {
		if f.Roadmap != tracker.RoadmapNow {
			continue
		}
		for _, t := range f.Tickets {
			if t.Closed || !r.mayStart(p.Path, f.ID) || !r.ticketAtRest(p.Path, f.ID, t.Number) {
				continue
			}
			for _, pr := range t.PRs {
				if !r.mayStart(p.Path, f.ID) {
					break // the rebase of the Ticket's other PR just started
				}
				tries := r.conflictTries(p.Path, f.ID, t.Number, pr.Number)
				// A PR with tries is read even when the board says it is
				// fine: that is how its tries end.
				if tries == 0 && (pr.State != tracker.PROpen || pr.Merge != tracker.MergeDirty) {
					continue
				}
				state, err := r.d.Conflict(p.Path, f.ID, t.Number, pr.Number)
				if err != nil {
					r.d.Log.Error("autopilot conflict read failed", "project", p.Path, "feature", f.ID, "ticket", t.Number, "pr", pr.Number, "err", err)
					continue
				}
				step := Step{Project: p.Path, Feature: f.ID, Ticket: t.Number, Skill: SkillConflictFix}
				switch {
				case state == ConflictGone:
					r.setConflictTries(step, pr.Number, 0)
					gone = gone || tries > 0
				case state != ConflictStays:
				case tries >= MaxConflictFixes:
					// After the user's Ask the Agent to fix this records the
					// Stop point again, once their turn is over (ConflictSkip
					// until then).
					r.recordUnlessRepeated(Event{Step: step, Kind: KindStop, Reason: ReasonConflicts, PR: pr.Number})
				case !r.reserve(p.Path):
				default:
					step.Round = r.conflictRounds(step) + 1
					id, err := r.d.FixConflict(p.Path, f.ID, t.Number, pr.Number)
					if err != nil {
						r.unreserve(p.Path)
						// The next look tries again.
						r.d.Log.Error("autopilot conflict fix failed", "project", p.Path, "feature", f.ID, "ticket", t.Number, "pr", pr.Number, "err", err)
						r.recordUnlessRepeated(Event{Step: step, Kind: KindFailed, Error: err.Error(), PR: pr.Number})
						continue
					}
					r.setConflictTries(step, pr.Number, tries+1)
					r.record(step, id)
				}
			}
		}
	}
	return gone
}

// setHeld notes what the Project's look found held.
func (r *Runner) setHeld(project string, h hold) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.held[project] = h
}

// mayStart reports whether the running look at project may start a turn of
// feature: a turn slot is free, and no turn of feature runs or waits at a
// Stop point, also none this look started. Every path that starts a turn
// asks it first, then takes a place under the cap across Projects right
// before the start (reserve), and records the turn with record, which takes
// the slot. The cap is asked last, so a look at the cap still records the
// Stop points it finds.
func (r *Runner) mayStart(project, feature string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	h := r.held[project]
	_, held := h.by[feature]
	return !held && h.free > 0
}

// freeSlots is how many turn slots of project the running look has left.
func (r *Runner) freeSlots(project string) int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.held[project].free
}

// FixesConflictNext reports whether Autopilot is about to send a rebase
// turn for PR pr of the Ticket, so the user doesn't get the Conflicts
// with main item yet: it has tries left, its latest look left the Feature
// free with a free turn slot, or held by this Ticket's own rebase
// turn, and that turn neither failed to start nor ended with its Session
// exited. Unless its own turn runs, the turns that run in all Projects must
// be below the cap right now. A start under way doesn't count here: it may
// be this rebase turn's. Another Feature's Stop point doesn't matter.
// Anything else, and the item shows: a PR never waits on a turn that
// can't come (#296).
func (r *Runner) FixesConflictNext(project, feature, ticket string, pr int) bool {
	if r.conflictTries(project, feature, ticket, pr) >= MaxConflictFixes {
		return false
	}
	running, most := r.MachineTurns()
	atCap := most > 0 && running >= most
	r.mu.Lock()
	defer r.mu.Unlock()
	h, looked := r.held[project]
	switch by, held := h.by[feature]; {
	case held && (by.Ticket != ticket || by.Skill != SkillConflictFix):
		return false
	case !held && (atCap || looked && h.free < 1):
		return false
	}
	for i := len(r.rec.History) - 1; i >= 0; i-- {
		if e := r.rec.History[i]; !e.AsideFromSteps() && e.Project == project && e.Feature == feature && e.Ticket == ticket {
			return (e.Kind != KindFailed || e.Skill != SkillConflictFix) && (e.Kind != KindStop || e.Reason != ReasonExited)
		}
	}
	return true
}

// conflictTries is how many rebase turns Autopilot sent for PR pr's
// conflict.
func (r *Runner) conflictTries(project, feature, ticket string, pr int) int {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, c := range r.rec.Conflicts {
		if c.Project == project && c.Feature == feature && c.Ticket == ticket && c.PR == pr {
			return c.Tries
		}
	}
	return 0
}

// conflicting reports whether a PR of the Ticket has tries: Autopilot
// asked for a rebase and hasn't read the PR as free of conflicts since.
func (r *Runner) conflicting(project, feature, ticket string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return slices.ContainsFunc(r.rec.Conflicts, func(c ConflictTries) bool {
		return c.Project == project && c.Feature == feature && c.Ticket == ticket
	})
}

// ConflictStop reports whether the Ticket waits at the Stop point
// ReasonConflicts, and returns that Stop point.
func (r *Runner) ConflictStop(project, feature, ticket string) (Event, bool) {
	e, waits := r.Waiting(project, feature, ticket)
	return e, waits && e.Reason == ReasonConflicts
}

// setConflictTries sets the tries of PR pr of step's Ticket; 0 forgets
// them.
func (r *Runner) setConflictTries(step Step, pr, tries int) {
	r.mu.Lock()
	defer r.mu.Unlock()
	i := slices.IndexFunc(r.rec.Conflicts, func(c ConflictTries) bool {
		return c.Project == step.Project && c.Feature == step.Feature && c.Ticket == step.Ticket && c.PR == pr
	})
	switch {
	case i < 0 && tries == 0:
		return
	case tries == 0:
		r.rec.Conflicts = slices.Delete(r.rec.Conflicts, i, i+1)
	case i < 0:
		r.rec.Conflicts = append(r.rec.Conflicts, ConflictTries{Project: step.Project, Feature: step.Feature, Ticket: step.Ticket, PR: pr, Tries: tries})
	default:
		r.rec.Conflicts[i].Tries = tries
	}
	r.save()
}

// conflictRounds counts the rebase turns Autopilot ever sent for step's
// Ticket.
func (r *Runner) conflictRounds(step Step) int {
	r.mu.Lock()
	defer r.mu.Unlock()
	n := 0
	for _, a := range r.rec.Actions {
		if a.Project == step.Project && a.Feature == step.Feature && a.Ticket == step.Ticket && a.Skill == SkillConflictFix {
			n++
		}
	}
	return n
}

// updateBranches runs Update branch on Autopilot's own PRs that are only
// behind main: the first write Autopilot starts without a click
// (ADR-0016). A PR is Autopilot's when it belongs to a Ticket Autopilot
// ran a skill on, in a Feature in Now; Deps.UpdateBranch checks the PR's
// branch and Session. It runs also while no turn slot is free or another
// Ticket holds the Feature, since a Ticket that waits for its merge would
// otherwise fall behind unseen. It leaves a Ticket alone while a turn of
// it runs or a fix waits to start: that turn pushes to the branch, and an
// update under it makes the push fail.
//
// A failed update is logged and tried again at the next look, as a failed
// start is. It gets no event: the PR still shows Update branch, which
// answers the user's click with gh's message.
// features and ok are the board the look read.
func (r *Runner) updateBranches(p Project, features []tracker.Feature, ok bool) {
	if r.d.UpdateBranch == nil || !ok || !r.workedOnTickets(p.Path) {
		return // nothing of Autopilot's, or no board to read it from
	}
	for _, f := range features {
		if f.Roadmap != tracker.RoadmapNow {
			continue
		}
		for _, t := range f.Tickets {
			if t.Closed || !r.ticketAtRest(p.Path, f.ID, t.Number) {
				continue
			}
			for _, pr := range t.PRs {
				if pr.State != tracker.PROpen || pr.Checks != tracker.ChecksPassed || pr.Merge != tracker.MergeBehind {
					continue
				}
				updated, err := r.d.UpdateBranch(p.Path, f.ID, t.Number, pr.Number)
				if err != nil {
					r.d.Log.Error("autopilot update branch failed", "project", p.Path, "feature", f.ID, "ticket", t.Number, "pr", pr.Number, "err", err)
					continue
				}
				if updated {
					r.recordBranchUpdate(Step{Project: p.Path, Feature: f.ID, Ticket: t.Number}, pr.Number)
				}
			}
		}
	}
}

// workedOnTickets reports whether Autopilot ran a skill on any Ticket of
// project.
func (r *Runner) workedOnTickets(project string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return slices.ContainsFunc(r.rec.Actions, func(a Action) bool { return a.Project == project && a.Ticket != "" })
}

// ticketAtRest reports whether Autopilot ran a skill on the Ticket and no
// turn of it runs or waits to start. The Session of its latest turn says
// whether one runs, so a turn the user started there counts too: it is
// Starting, Working, or Waiting on a permission request. A Session that
// exited or is closed runs none. Else the latest turn must have its
// verdict, and no fix the user asked for may wait. A turn that ended in
// that Session and has no verdict yet counts as running (TurnEnding).
func (r *Runner) ticketAtRest(project, feature, ticket string) bool {
	r.mu.Lock()
	last, ok := r.lastActionOfTicket(project, feature, ticket)
	r.mu.Unlock()
	if !ok || r.revising(project, feature, ticket) {
		return false
	}
	// The Session first, then the mark and the verdict: fh sets the mark
	// before the Session leaves Working, so a Session read as idle here
	// has its mark or its verdict in the record. Read the other way round,
	// a turn that ends in between shows neither (#654).
	d, err := r.d.Sessions.Get(last.Session)
	r.mu.Lock()
	now, _ := r.lastActionOfTicket(project, feature, ticket)
	classifying := r.ending[now.Session] > 0
	r.mu.Unlock()
	if classifying || now.Session != last.Session {
		return false // a turn ends, or a new one started since the read
	}
	switch {
	case err != nil || d.State == session.Exited:
		return true
	case d.State == session.Starting || d.State == session.Working || d.Waiting == session.WaitingPermission:
		return false
	}
	return now.Verdict != "" // read after the Session: a verdict TurnEnded just recorded counts
}

// lastActionOfTicket is Autopilot's latest Action on the Ticket. The caller
// holds r.mu.
func (r *Runner) lastActionOfTicket(project, feature, ticket string) (Action, bool) {
	for i := len(r.rec.Actions) - 1; i >= 0; i-- {
		if a := r.rec.Actions[i]; a.Project == project && a.Feature == feature && a.Ticket == ticket {
			return a, true
		}
	}
	return Action{}, false
}

func (r *Runner) recordBranchUpdate(step Step, pr int) {
	r.mu.Lock()
	defer r.mu.Unlock()
	e := Event{Step: step, Kind: KindUpdateBranch, Time: time.Now().UTC(), PR: pr}
	r.rec.History = append(r.rec.History, e)
	r.did(e)
	r.save()
}

// lastReview is Autopilot's latest review or Rework round of step's
// Ticket.
func (r *Runner) lastReview(step Step) (Action, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for i := len(r.rec.Actions) - 1; i >= 0; i-- {
		a := r.rec.Actions[i]
		if a.Project == step.Project && a.Feature == step.Feature && a.Ticket == step.Ticket && (a.Skill == step.Skill || a.Skill == SkillRework) {
			return a, true
		}
	}
	return Action{}, false
}

// reviewFailed reports whether a is a code review that found problems to
// fix: the start of a Rework round, not a Stop point.
func reviewFailed(a Action) bool {
	s := tracker.TicketStep(tracker.StageReview)
	return s != nil && a.Skill == s.Skill && a.Verdict == classify.Changes
}

// WaitsForUser is the set of project's Features where Autopilot waits for
// the user, on the board board reads: the Autopilot decision (Decide)
// finds that the Feature's turn ended at a Stop point, or its Session
// exited first. Autopilot takes no step of such a Feature until the user
// answers or closes that Session, so the Inbox offers Resume on its
// branches meanwhile (#564). It reads only.
func (r *Runner) WaitsForUser(project string, board func() ([]tracker.Feature, bool)) map[string]bool {
	features, ok := board()
	waits := map[string]bool{}
	for _, t := range Decide(r.snapshot(project, features, ok)).FeatureTurns {
		if !t.Running {
			waits[t.Step.Feature] = true
		}
	}
	return waits
}

// Exclusive runs fn while no Step of project runs, and keeps the next Step
// waiting until fn returns. The Inbox's Resume checks and starts under it,
// so it and Autopilot's resume can't both start on one branch (#564).
func (r *Runner) Exclusive(project string, fn func()) {
	unlock := r.lockProject(project)
	defer unlock()
	fn()
}

// ticketClosed reports whether step's Ticket is closed on the board. A
// Feature-level step (no Ticket) and a Ticket the board doesn't list are
// not: their wait stays.
func ticketClosed(features []tracker.Feature, step Step) bool {
	if step.Ticket == "" {
		return false
	}
	i := slices.IndexFunc(features, func(f tracker.Feature) bool { return f.ID == step.Feature })
	return i >= 0 && slices.ContainsFunc(features[i].Tickets, func(t tracker.Ticket) bool {
		return t.Number == step.Ticket && t.Closed
	})
}

// inNow reports whether Feature id is in Roadmap Now on the board.
func inNow(features []tracker.Feature, id string) bool {
	return slices.ContainsFunc(features, func(f tracker.Feature) bool {
		return f.ID == id && f.Roadmap == tracker.RoadmapNow
	})
}

// lastActionOf is the index of id's latest Action, or -1; the caller holds
// r.mu.
func (r *Runner) lastActionOf(id string) int {
	for i := len(r.rec.Actions) - 1; i >= 0; i-- {
		if r.rec.Actions[i].Session == id {
			return i
		}
	}
	return -1
}

// recordUnlessRepeated records e, a Stop point or a failed start Autopilot
// met while looking at the Project, unless an event of the same kind,
// skill and reason is already the latest of its Feature or Ticket:
// Autopilot looks again on every interval, and one wait or one failing
// step is one event, even when a retry fails with another error.
func (r *Runner) recordUnlessRepeated(e Event) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for i := len(r.rec.History) - 1; i >= 0; i-- {
		if h := r.rec.History[i]; !h.AsideFromSteps() && h.Project == e.Project && h.Feature == e.Feature && h.Ticket == e.Ticket {
			if h.Kind == e.Kind && h.Skill == e.Skill && h.Reason == e.Reason {
				return
			}
			break
		}
	}
	e.Time = time.Now().UTC()
	r.rec.History = append(r.rec.History, e)
	r.did(e)
	r.save()
}

// reviewedStop is the Stop point of a Ticket whose review, step, ended
// done: Screenshot review until the user's Looks good when its PR changes
// a screen, else merge; empty while fh can't tell. A Ticket already at
// either Stop point stays there, so a wait reads gh once, not every look.
func (r *Runner) reviewedStop(p Project, step Step, t tracker.Ticket) string {
	if e, ok := r.Waiting(step.Project, step.Feature, step.Ticket); ok && e.Skill == step.Skill &&
		(e.Reason == ReasonMerge || e.Reason == ReasonScreenshot) {
		return e.Reason
	}
	if r.d.ScreenReview == nil || r.answered(step, AnswerLooksGood) {
		return ReasonMerge
	}
	stops, ok := r.d.ScreenReview(p.Path, t)
	switch {
	case !ok:
		return ""
	case stops:
		return ReasonScreenshot
	default:
		return ReasonMerge
	}
}

// answered reports whether the user gave answer at a Stop point of step
// since Autopilot last ran it.
func (r *Runner) answered(step Step, answer string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	for i := len(r.rec.History) - 1; i >= 0; i-- {
		switch e := r.rec.History[i]; {
		case e.Step != step:
		case e.Kind == KindSkill:
			return false
		case e.Kind == KindUser && e.Answer == answer:
			return true
		}
	}
	return false
}

// Waiting returns the Stop point a Feature's Ticket ("" for the Feature
// itself) waits at: its latest event, if that is a Stop point.
func (r *Runner) Waiting(project, feature, ticket string) (Event, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for i := len(r.rec.History) - 1; i >= 0; i-- {
		if e := r.rec.History[i]; !e.AsideFromSteps() && e.Project == project && e.Feature == feature && e.Ticket == ticket {
			return e, e.Kind == KindStop
		}
	}
	return Event{}, false
}

func (r *Runner) took(step Step) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return slices.ContainsFunc(r.rec.Actions, func(a Action) bool { return a.Step == step })
}

// StartsRetro: Autopilot starts the retro of feature once its Spec is
// closed, if the Feature is in Now. It does so only for a Feature it worked
// on, and once (stepFeature).
func (r *Runner) StartsRetro(project, feature string) bool {
	s := tracker.FeatureStep(tracker.StageShipped)
	return s != nil && r.worked(project, feature) && !r.took(Step{Project: project, Feature: feature, Skill: s.Skill})
}

func (r *Runner) worked(project, feature string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return slices.ContainsFunc(r.rec.Actions, func(a Action) bool { return a.Project == project && a.Feature == feature })
}

// record records the turn of step a look just started in Session id, and
// takes a turn slot and step's Feature for it. The start had its place
// under the cap from reserve; from here on its Action counts instead. Both
// change under one lock, so no count sees the turn twice or not at all.
func (r *Runner) record(step Step, id string) {
	r.machine.Lock()
	defer r.machine.Unlock()
	r.mu.Lock()
	defer r.mu.Unlock()
	now := time.Now().UTC()
	r.starting--
	r.rec.Actions = append(r.rec.Actions, Action{Step: step, Time: now, Session: id})
	// The turn takes its slot under the lock that saves it, so whoever the
	// save tells (FixesConflictNext) finds it taken.
	h := r.held[step.Project]
	h.by[step.Feature] = step
	h.free--
	r.held[step.Project] = h
	e := Event{Step: step, Kind: KindSkill, Time: now, Session: id}
	r.rec.History = append(r.rec.History, e)
	r.did(e)
	r.save()
}

// did adds e, which a look at its Project just recorded, to that look's
// Look; the caller holds r.mu. Only Step's paths record this way, under
// the Project's lock, so no other event gets in.
func (r *Runner) did(e Event) {
	if l, ok := r.looking[e.Project]; ok {
		r.looking[e.Project] = append(l, e)
	}
}

// save writes the record; the caller holds r.mu. A failed write loses the
// record of this step, which a restart would repeat; the log says so.
func (r *Runner) save() {
	if err := r.d.Save(r.rec); err != nil {
		r.d.Log.Error("save autopilot record failed", "err", err)
	}
	if r.d.Changed != nil {
		r.d.Changed()
	}
}

// Answered records what the user did at a Stop point: step is the step
// the Stop point waited before, answer one of the Answer constants. The
// caller has already written what the answer changes (ADR-0014) and steps
// the Project next.
func (r *Runner) Answered(step Step, answer string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.rec.History = append(r.rec.History, Event{Step: step, Kind: KindUser, Time: time.Now().UTC(), Answer: answer})
	r.save()
}

// Rejected records the user's Reject at Approve spec, and the revision it
// asks for: SkillRevise on the Spec ref of Feature feature, with note. The
// caller has already written the note to the Spec (ADR-0014) and steps the
// Project next, which starts the revision.
func (r *Runner) Rejected(project, feature, ref, note string) {
	step := Step{Project: project, Feature: feature, Skill: SkillRevise}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.rec.History = append(r.rec.History, Event{Step: step, Kind: KindUser, Time: time.Now().UTC(), Answer: AnswerReject})
	r.rec.Revisions = append(r.rec.Revisions, Revision{Step: step, Ref: ref, Note: note})
	r.save()
}

// RequestedChanges records the user's Request changes at a Screenshot
// review Stop point that waited before step, and the fix it asks for:
// SkillFix on the Ticket ref, in its Worktree on branch, with note. The
// caller has already posted the note on the PR (ADR-0014) and steps the
// Project next, which starts the fix (#227).
func (r *Runner) RequestedChanges(step Step, ref, branch, note string) {
	fix := Step{Project: step.Project, Feature: step.Feature, Ticket: step.Ticket, Skill: SkillFix}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.rec.History = append(r.rec.History, Event{Step: step, Kind: KindUser, Time: time.Now().UTC(), Answer: AnswerRequestChanges})
	r.rec.Revisions = append(r.rec.Revisions, Revision{Step: fix, Ref: ref, Branch: branch, Note: note})
	r.save()
}

// AnsweredAt is when the user last gave answer at a Stop point of a
// Feature's Ticket ("" for the Feature itself); ok is false when they
// never did.
func (r *Runner) AnsweredAt(project, feature, ticket, answer string) (at time.Time, ok bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for i := len(r.rec.History) - 1; i >= 0; i-- {
		if e := r.rec.History[i]; e.Kind == KindUser && e.Answer == answer &&
			e.Project == project && e.Feature == feature && e.Ticket == ticket {
			return e.Time, true
		}
	}
	return time.Time{}, false
}

// revising reports whether a revision of a Feature's Ticket waits to
// start: its Stop point is answered, so Autopilot doesn't record it again.
func (r *Runner) revising(project, feature, ticket string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return slices.ContainsFunc(r.rec.Revisions, func(v Revision) bool {
		return v.Project == project && v.Feature == feature && v.Ticket == ticket
	})
}

// ticketSession is the Ticket's own Autopilot Session, if it hasn't
// exited: where its change was made, as for its review.
func (r *Runner) ticketSession(step Step) string {
	for _, s := range r.d.Sessions.List() {
		if s.Autopilot && s.Project == step.Project && s.State != session.Exited &&
			s.Link != nil && s.Link.Feature == step.Feature && s.Link.Ticket == step.Ticket {
			return s.ID
		}
	}
	return ""
}

// revise starts p's waiting revisions, oldest first, one per Feature, while
// a turn slot is free and the Feature isn't held. A revision that fails to
// start stays, and the next look tries again; it doesn't keep another
// Feature's waiting.
func (r *Runner) revise(p Project) {
	r.mu.Lock()
	waiting := slices.Clone(r.rec.Revisions)
	r.mu.Unlock()
	failed := map[string]bool{} // a Feature's revisions keep their order
	for _, rev := range waiting {
		if rev.Project != p.Path || failed[rev.Feature] || !r.mayStart(p.Path, rev.Feature) {
			continue
		}
		failed[rev.Feature] = !r.startRevision(p, rev)
	}
}

// startRevision starts rev as the next turn of the Autopilot Session that
// wrote the Spec, or the Ticket's own Session for a fix, or in a new
// Session when that one is gone or exited; it reports whether it did.
func (r *Runner) startRevision(p Project, rev Revision) bool {
	id := r.specWriter(rev.Step)
	if rev.Ticket != "" {
		id = r.ticketSession(rev.Step)
	}
	if !r.reserve(p.Path) {
		return false
	}
	var err error
	if id != "" {
		err = r.d.FollowUp(id, rev.Skill, rev.Ref, rev.Note)
	} else {
		id, err = r.d.Start(Start{Project: p.Path, Agent: p.Agent, Skill: rev.Skill, Ref: rev.Ref, Note: rev.Note,
			Branch: rev.Branch, Link: tracker.Link{Feature: rev.Feature, Ticket: rev.Ticket}})
	}
	if err != nil {
		r.unreserve(p.Path)
		r.d.Log.Error("autopilot revision failed", "project", p.Path, "feature", rev.Feature, "err", err)
		r.recordUnlessRepeated(Event{Step: rev.Step, Kind: KindFailed, Session: id, Error: err.Error()})
		return false
	}
	r.mu.Lock()
	if j := slices.Index(r.rec.Revisions, rev); j >= 0 {
		r.rec.Revisions = slices.Delete(r.rec.Revisions, j, j+1)
	}
	r.mu.Unlock()
	r.record(rev.Step, id) // saves the record, with the revision gone
	return true
}

// specWriter is the Autopilot Session that wrote step's Spec, if it hasn't
// exited: the Session whose latest step was a revision of that Spec.
func (r *Runner) specWriter(step Step) string {
	for _, s := range r.d.Sessions.List() {
		if !s.Autopilot || s.Project != step.Project || s.State == session.Exited ||
			s.Link == nil || s.Link.Feature != step.Feature || s.Link.Ticket != "" {
			continue
		}
		r.mu.Lock()
		i := r.lastActionOf(s.ID)
		wrote := i >= 0 && r.rec.Actions[i].Step == step
		r.mu.Unlock()
		if wrote {
			return s.ID
		}
	}
	return ""
}

func lastAgentMessage(items []session.Item) string {
	for i := len(items) - 1; i >= 0; i-- {
		if items[i].Type == "agent" {
			return items[i].Text
		}
	}
	return ""
}
