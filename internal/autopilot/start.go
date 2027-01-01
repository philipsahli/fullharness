package autopilot

import (
	"context"
	"slices"
	"time"

	"github.com/philipsahli/fullharness/internal/classify"
	"github.com/philipsahli/fullharness/internal/session"
	"github.com/philipsahli/fullharness/internal/tracker"
)

// How a look starts a turn: whether it may (mayStart), one place under the
// limits for it (reserve), and the start itself (begin).

// lookState is what the latest look at a Project found and did. Runner.mu
// guards it. It stays after the look, for FixesConflictNext and
// stepCapped, until the next one.
type lookState struct {
	// by: Feature → the step that holds it, a turn that runs or waits at a
	// Stop point, also one the look started. Nil until a look decided.
	by map[string]Step
	// running is the Project's turns that run, and limit how many may, as
	// last read.
	running, limit int
	// looking: the look still runs, and did are the events it recorded so
	// far, for its Look.
	looking bool
	did     []Event
	// stopped: the user switched Autopilot off, or fh started to update,
	// since the look began, so it starts nothing more.
	stopped bool
	// capped: the look had a turn to start and found no place under
	// MaxTurns. gaveBack: it gave a place back, because the start it was
	// for failed.
	capped, gaveBack bool
}

// state is the lookState of project; the caller holds r.mu.
func (r *Runner) state(project string) *lookState {
	st, ok := r.looks[project]
	if !ok {
		st = &lookState{}
		r.looks[project] = st
	}
	return st
}

// turnStart is one turn a look is about to start.
type turnStart struct {
	step Step
	what string // names the start in fh.log: "start", "resume", …
	// session is the Session the turn goes to as its next message, "" for
	// a new one. pr and branch are the PR and the branch it is about, if
	// any. All three are for the event and the log line of a failed start.
	session string
	pr      int
	branch  string
	// anywhere: the turn starts also outside Roadmap Now, because the user
	// asked for it (a revision).
	anywhere bool
	// run starts the turn and returns its Session.
	run func() (session string, err error)
}

// begin starts turn t if the limits have a place for it, and records it; it
// reports whether it did. Every path that starts a turn ends here, after
// it asked mayStart. A start that fails, or panics, gives its place back.
// A failed one is logged and recorded, and the next look tries again.
func (r *Runner) begin(t turnStart) bool {
	if !r.reserve(t) {
		return false
	}
	recorded := false
	defer func() {
		if !recorded {
			r.unreserve(t.step.Project)
		}
	}()
	id, err := t.run()
	if err != nil {
		attrs := []any{"project", t.step.Project, "feature", t.step.Feature, "ticket", t.step.Ticket, "skill", t.step.Skill}
		if t.session != "" {
			attrs = append(attrs, "session", t.session)
		}
		if t.pr != 0 {
			attrs = append(attrs, "pr", t.pr)
		}
		if t.branch != "" {
			attrs = append(attrs, "branch", t.branch)
		}
		r.d.Log.Error("autopilot "+t.what+" failed", append(attrs, "err", err)...)
		r.recordUnlessRepeated(Event{Step: t.step, Kind: KindFailed, Session: t.session, Error: err.Error(), PR: t.pr})
		return false
	}
	r.record(t.step, id)
	recorded = true
	return true
}

// mayStart reports whether the running look at project may start a turn of
// feature: a turn slot is free, and no turn of feature runs or waits at a
// Stop point, also none this look started. Every path that starts a turn
// asks it first, then begin, which asks for a place under the cap across
// Projects right before the start. The cap is asked last, so a look at the
// cap still records the Stop points it finds.
func (r *Runner) mayStart(project, feature string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	st := r.state(project)
	_, held := st.by[feature]
	return !held && !st.stopped && st.running < st.limit
}

// reserve takes a place for turn t, which the running look at its Project
// is about to start, and reports whether it did. A look can make several
// starts, each of which takes a while, so reserve reads again what the user
// or fh may have changed since: the Autopilot switch, an update of fh, the
// turns at once, and Roadmap Now on the board fh has cached. A board that
// can't be read now changes nothing.
//
// The place under the cap across Projects is taken before the start, not
// when it is recorded, so two Projects that step at once can't both take
// the last one. record turns it into the turn's own; unreserve gives it
// back when the start failed.
//
// Once the cap refused a look, it starts nothing more, also when a turn
// ends meanwhile: that turn's end steps the Project again (stepCapped), and
// the lowest issue number goes first.
func (r *Runner) reserve(t turnStart) bool {
	project := t.step.Project
	leftNow := false
	if !t.anywhere {
		features, ok := r.d.Board(project, false)
		leftNow = ok && !inNow(features, t.step.Feature)
	}
	// After the board, which can wait for gh.
	on := !r.paused() && slices.ContainsFunc(r.d.Projects(), func(p Project) bool { return p.Path == project })
	limit := r.turnLimit(project)

	r.machine.Lock()
	defer r.machine.Unlock()
	sessions := r.d.Sessions.List()
	r.mu.Lock()
	defer r.mu.Unlock()
	st := r.state(project)
	st.limit = limit
	switch {
	case !on:
		st.stopped = true
		return false
	case leftNow || st.running >= limit:
		return false
	case st.capped || r.fullIn(sessions):
		st.capped = true
		return false
	}
	r.starting[project] = make(chan struct{})
	return true
}

// unreserve gives the place of reserve back: the start of project's turn
// failed.
func (r *Runner) unreserve(project string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.startOver(project)
	r.state(project).gaveBack = true
}

// startOver ends the start that ran in project; the caller holds r.mu.
func (r *Runner) startOver(project string) {
	close(r.starting[project])
	delete(r.starting, project)
}

// waitForStart waits until the start that runs in project right now ("":
// in each Project) is over, and reports false once ctx ends. A turn can
// end, or its Session exit, before the start that made it returned; it has
// no Action yet then, and what is known about it would be lost.
func (r *Runner) waitForStart(ctx context.Context, project string) bool {
	var starts []chan struct{}
	r.mu.Lock()
	for p, over := range r.starting {
		if project == "" || p == project {
			starts = append(starts, over)
		}
	}
	r.mu.Unlock()
	for _, over := range starts {
		select {
		case <-over:
		case <-ctx.Done():
		}
	}
	return ctx.Err() == nil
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
	r.startOver(step.Project)
	r.rec.Actions = append(r.rec.Actions, Action{Step: step, Time: now, Session: id})
	// The turn takes its slot under the lock that saves it, so whoever the
	// save tells (FixesConflictNext) finds it taken.
	st := r.state(step.Project)
	st.by[step.Feature] = step
	st.running++
	e := Event{Step: step, Kind: KindSkill, Time: now, Session: id}
	r.rec.History = append(r.rec.History, e)
	r.did(e)
	r.save()
}

// paused reports whether fh is updating (Deps.Paused).
func (r *Runner) paused() bool { return r.d.Paused != nil && r.d.Paused() }

// turnLimit is project's turns at once, as set right now.
func (r *Runner) turnLimit(project string) int {
	if r.d.TurnLimit == nil {
		return 1
	}
	return max(r.d.TurnLimit(project), 1)
}

// atCap reports whether running turns in all Projects reach most, the cap
// on them; below 1 there is no cap.
func atCap(running, most int) bool { return most > 0 && running >= most }

// full reports whether the turns of all Projects, with those that start
// right now, reach MaxTurns.
func (r *Runner) full() bool {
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
	return atCap(RunningTurns(r.rec.Actions, sessions)+len(r.starting), r.d.MaxTurns)
}

// tree says what a turn with no Ticket branch finds where it runs: in its
// Feature's own Worktree, or in the main tree, which all Features share on
// the local tracker.
type tree int

const (
	// treeStart: a new Session starts there. The start fails, and says so,
	// while the user's own Session is live there, or another Feature's
	// that is done with its turn (#422).
	treeStart tree = iota
	// treeOwn: the Feature's own Autopilot Session is there, at rest, so
	// the turn is its next message (#362).
	treeOwn
	// treeBusy: another Feature's Autopilot turn runs there, or the
	// Feature's own Session isn't at rest. The turn waits.
	treeBusy
)

// featureTree reads what a turn of feature finds there right now, and the
// Session for treeOwn. It doesn't take the look's list of Sessions: a start
// of this look may have taken the main tree since.
func (r *Runner) featureTree(project, feature string) (id string, found tree) {
	if r.d.FeatureWorktree == nil {
		return "", treeStart
	}
	wt := r.d.FeatureWorktree(project, feature)
	sessions := r.d.Sessions.List()
	i := slices.IndexFunc(sessions, func(s session.Summary) bool {
		return wt != "" && s.Worktree == wt && s.State != session.Exited
	})
	if i < 0 {
		return "", treeStart
	}
	s := sessions[i]
	r.mu.Lock()
	defer r.mu.Unlock()
	// Read after the Session, as in ticketAtRest: a turn that ended by the
	// time the list was read has its mark or its verdict here.
	last := r.lastActionOf(s.ID)
	if last < 0 {
		return "", treeStart
	}
	switch a := r.rec.Actions[last]; {
	case a.Feature == feature && r.ending[s.ID] == 0 && a.Verdict == classify.Done && idle(s):
		return s.ID, treeOwn
	case a.Feature == feature || a.runs(s.State):
		return "", treeBusy
	default:
		return "", treeStart
	}
}

// SharesMainTree reports whether the turns with no Ticket branch of all
// project's features run in its main tree, as on the local tracker
// (Snapshot.SharedMainTree).
func (r *Runner) SharesMainTree(project string, features []tracker.Feature) bool {
	return r.d.FeatureWorktree != nil && len(features) > 0 && r.d.FeatureWorktree(project, features[0].ID) == project
}
