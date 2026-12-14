package app

import (
	"cmp"
	"context"
	"log/slog"
	"reflect"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/philipsahli/fullharness/internal/autopilot"
	"github.com/philipsahli/fullharness/internal/autopilot/status"
	"github.com/philipsahli/fullharness/internal/project"
	"github.com/philipsahli/fullharness/internal/session"
	"github.com/philipsahli/fullharness/internal/tracker"
)

// autopilotStatuses keeps every Feature's Autopilot status (ADR-0013) for
// the snapshot, and sends an "autopilot" event with all of them when one
// changes. It works them out again in its own goroutine whenever it is
// kicked: the history, a Session or a Project changed. The snapshot reads
// the last result, so a tab connecting never waits on a gh call. Each
// Autopilot status keeps the time it began (status.Stamp).
type autopilotStatuses struct {
	kick chan struct{}

	mu  sync.Mutex
	all []status.Status
}

func newAutopilotStatuses() *autopilotStatuses {
	return &autopilotStatuses{kick: make(chan struct{}, 1), all: []status.Status{}}
}

// Kick asks for the statuses to be worked out again. It never blocks:
// kicks that arrive while one waits are one.
func (a *autopilotStatuses) Kick() {
	select {
	case a.kick <- struct{}{}:
	default:
	}
}

// List is the last Autopilot statuses worked out; never nil.
func (a *autopilotStatuses) List() []status.Status {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.all
}

// run works the Autopilot statuses out on each kick, and each interval for
// tracker changes nobody kicks for, until ctx ends. It broadcasts them only
// when they changed. then runs after each round: what else fh works out
// from the same inputs (the Inbox's PR items).
func (a *autopilotStatuses) run(ctx context.Context, interval time.Duration, compute func(prev []status.Status) []status.Status, broadcast func(any), then func(context.Context)) {
	t := time.NewTicker(interval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-a.kick:
		case <-t.C:
		}
		prev := a.List()
		next := status.Stamp(prev, compute(prev), time.Now().UTC())
		a.mu.Lock()
		same := reflect.DeepEqual(a.all, next)
		if !same {
			a.all = next
		}
		a.mu.Unlock()
		if !same {
			broadcast(map[string]any{"type": "autopilot", "statuses": next})
		}
		then(ctx)
	}
}

// statusLog writes an "autopilot status" line to fh.log each time a
// Feature's Autopilot status changes (#661), so a reader can follow
// Autopilot without the UI. It keeps the last line it logged of each
// Feature; one that starts empty logs every Feature in Now once, which
// answers "what did Autopilot find after the restart". Only the
// autopilotStatuses goroutine calls it, so it takes no lock.
type statusLog struct {
	log  *slog.Logger
	last map[featureKey][]any // the attributes last logged
}

// featureKey is whose line it is: a Feature's, or, with no Feature, one of
// the Project's own Stop points, which its reason tells apart (#703).
type featureKey struct {
	project, feature string
	reason           status.Reason
}

func keyOf(s status.Status) featureKey {
	if s.Feature == "" {
		return featureKey{s.Project, "", s.Reason}
	}
	return featureKey{s.Project, s.Feature, ""}
}

func newStatusLog(log *slog.Logger) *statusLog {
	return &statusLog{log: log, last: map[featureKey][]any{}}
}

// note logs each of a Project's statuses whose line differs from the last
// one logged for its Feature. It follows only the Features in Now on the
// board just read, and only when on, the Project's Autopilot switch: from
// the same read as the statuses, so the two can't disagree. A Feature it
// doesn't follow, also one whose turn runs on outside Now or with
// Autopilot off (ADR-0013), or one that is Done outside Now, logs nothing
// and is forgotten, so its return logs again.
func (l *statusLog) note(project string, on bool, board []tracker.Feature, statuses []status.Status) {
	follow := map[string]bool{}
	for _, f := range board {
		follow[f.ID] = on && f.Roadmap == tracker.RoadmapNow
	}
	// "" is the Project's own statuses, its Roadmap candidates (#702) and
	// Triage proposal (#703) Stop points. Each comes and goes, so it logs
	// again each time it comes back.
	follow[""] = on
	listed := map[featureKey]bool{}
	for _, s := range statuses {
		listed[keyOf(s)] = true
	}
	for key := range l.last {
		if key.project == project && (!follow[key.feature] || !listed[key]) {
			delete(l.last, key)
		}
	}
	for _, s := range statuses {
		key := keyOf(s)
		attrs := statusAttrs(s)
		if !follow[s.Feature] || slices.Equal(l.last[key], attrs) {
			continue
		}
		l.last[key] = attrs
		l.log.Info("autopilot status", attrs...)
	}
}

// keep forgets the Features of every Project not in projects: one removed,
// or whose folder is missing.
func (l *statusLog) keep(projects map[string]bool) {
	for key := range l.last {
		if !projects[key.project] {
			delete(l.last, key)
		}
	}
}

// statusAttrs are the attributes of s's line: the step or Stop point, and
// an idle reason with the numbers it names. Not the tool call or Since: a
// new tool call is no new status for the log, and a tool call's title must
// not reach it (ADR 0022).
func statusAttrs(s status.Status) []any {
	attrs := []any{"project", s.Project}
	add := func(k, v string) {
		if v != "" {
			attrs = append(attrs, k, v)
		}
	}
	add("feature", s.Feature) // none on the Project's own status (#702)
	attrs = append(attrs, "kind", s.Kind)
	add("skill", s.Skill)
	add("ticket", cmp.Or(s.Ticket, s.Why.Ticket)) // an idle status has no step of its own
	add("session", s.Session)
	add("reason", string(s.Reason))
	add("blocker", s.Why.Blocker)
	if s.Why.PR != 0 {
		attrs = append(attrs, "pr", s.Why.PR)
	}
	add("features", strings.Join(s.Why.Features, ","))
	add("candidates", strings.Join(autopilot.CandidateIDs(s.Candidates), ","))
	add("err", s.Error)
	return attrs
}

// computeAutopilotStatuses works out the Autopilot status of every
// Feature in every Project, with Autopilot on or off. A board that can't be
// read (gh failed) keeps the Project's prev Autopilot statuses, rather than
// dropping every badge until gh answers again. titles gets the title of each
// Feature it reads (running.go). updating: brew runs for an update, so
// Autopilot starts no turn (upgrade.go). logged gets the statuses of each
// board read, for fh.log; a Project whose board can't be read keeps the
// lines it logged, like its statuses. waits gives each Autopilot status
// that waits for the user its WaitingSince; a Project whose board can't be
// read keeps its waits too. merger.items runs right after this, in the same
// goroutine, so the waits' keep can't drop a PR item's wait it just made.
func computeAutopilotStatuses(reg *project.Registry, b *boards, sessions *session.Manager, pilot *autopilot.Runner, titles *featureTitles, updating bool, prev []status.Status, logged *statusLog, waits *waitStarts) []status.Status {
	out := []status.Status{}
	all, inbox := sessions.List(), sessions.Inbox()
	listed, known := map[string]bool{}, map[string]bool{}
	defer func() { logged.keep(listed); waits.keep(known) }()
	for _, p := range reg.List() {
		// A Project whose folder is missing keeps its waits: it may come
		// back.
		known[p.Path] = true
		if p.Missing {
			continue
		}
		listed[p.Path] = true
		// The Autopilot decision on a fresh snapshot each round, never the
		// runner's last look: a Session that exited since shows at once
		// (ADR 0030). The runner's look makes the same decision, from the
		// same Actions and history (Runner.Step).
		in := status.Input{Project: p.Path, On: p.Autopilot, Sessions: all, Inbox: inbox, Updating: updating,
			Actions: pilot.Actions(p.Path), TurnLimit: autopilot.TurnLimit}
		for _, h := range pilot.History(p.Path) {
			in.History = append(in.History, h.Events...)
		}
		board, ok := b.read(p.Path, false)
		if !ok {
			for _, s := range prev {
				if s.Project == p.Path {
					out = append(out, s)
				}
			}
			continue
		}
		tracker.Derive(board.Features, sessions.Links(p.Path))
		in.Features = board.Features
		// The runner's own check too, for the Features whose idle reason
		// it can be (#563).
		if p.Autopilot {
			for _, f := range board.Features {
				if f.Roadmap == tracker.RoadmapNow {
					in.NoSession = append(in.NoSession, pilot.NoSessions(p.Path, f, all)...)
				}
			}
		}
		titles.set(p.Path, board.Features)
		// A local board reads with no PRs when gh fails: its PRs' merge
		// waits are gone from this round, but they didn't end.
		_, _, _, prsRead := b.kept(p.Path)
		statuses := waits.statuses(p.Path, status.Of(in), prsRead)
		logged.note(p.Path, p.Autopilot, board.Features, statuses)
		out = append(out, statuses...)
	}
	return out
}
