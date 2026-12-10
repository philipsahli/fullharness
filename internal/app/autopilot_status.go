package app

import (
	"cmp"
	"context"
	"fmt"
	"log/slog"
	"reflect"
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
// autopilotStatuses goroutine calls note, so it takes no lock.
type statusLog struct {
	log  *slog.Logger
	last map[[2]string]string // project, feature: the attributes last logged
}

func newStatusLog(log *slog.Logger) *statusLog {
	return &statusLog{log: log, last: map[[2]string]string{}}
}

// note logs each status in all whose line differs from the last one logged
// for its Feature. on says whether a Project has Autopilot on. A Feature
// whose Project has Autopilot off, or that is not in Now, logs nothing and
// is forgotten, so its return logs again; so is one no longer listed.
func (l *statusLog) note(on func(project string) bool, all []status.Status) {
	seen := map[[2]string]bool{}
	for _, s := range all {
		if s.Kind == status.Off || s.OutsideNow || !on(s.Project) {
			continue
		}
		key := [2]string{s.Project, s.Feature}
		seen[key] = true
		attrs := statusAttrs(s)
		text := fmt.Sprint(attrs...)
		if l.last[key] == text {
			continue
		}
		l.last[key] = text
		l.log.Info("autopilot status", attrs...)
	}
	for key := range l.last {
		if !seen[key] {
			delete(l.last, key)
		}
	}
}

// statusAttrs are the attributes of s's line: the step or Stop point, and
// an idle reason with the numbers it names. Not the tool call or Since: a
// new tool call is no new status for the log, and a tool call's title must
// not reach it (ADR 0022).
func statusAttrs(s status.Status) []any {
	attrs := []any{"project", s.Project, "feature", s.Feature, "kind", s.Kind}
	add := func(k, v string) {
		if v != "" {
			attrs = append(attrs, k, v)
		}
	}
	add("skill", s.Skill)
	add("ticket", cmp.Or(s.Ticket, s.Why.Ticket)) // an idle status has no step of its own
	add("session", s.Session)
	add("reason", string(s.Reason))
	add("blocker", s.Why.Blocker)
	if s.Why.PR != 0 {
		attrs = append(attrs, "pr", s.Why.PR)
	}
	add("features", strings.Join(s.Why.Features, ","))
	add("err", s.Error)
	return attrs
}

// computeAutopilotStatuses works out the Autopilot status of every
// Feature in every Project, with Autopilot on or off. A board that can't be
// read (gh failed) keeps the Project's prev Autopilot statuses, rather than
// dropping every badge until gh answers again. titles gets the title of each
// Feature it reads (running.go). updating: brew runs for an update, so
// Autopilot starts no turn (upgrade.go).
func computeAutopilotStatuses(reg *project.Registry, b *boards, sessions *session.Manager, pilot *autopilot.Runner, titles *featureTitles, updating bool, prev []status.Status) []status.Status {
	out := []status.Status{}
	all, inbox := sessions.List(), sessions.Inbox()
	for _, p := range reg.List() {
		if p.Missing {
			continue
		}
		in := status.Input{Project: p.Path, On: p.Autopilot, Sessions: all, Inbox: inbox, Updating: updating}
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
		// The runner's own check, on the board just read, so the status
		// says busy exactly while the runner waits (#562).
		if by, held := pilot.Holding(p.Path, func() ([]tracker.Feature, bool) { return board.Features, true }); held {
			in.Holding = []string{by.Feature}
		}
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
		out = append(out, status.Of(in)...)
	}
	return out
}
