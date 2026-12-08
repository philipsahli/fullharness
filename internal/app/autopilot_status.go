package app

import (
	"context"
	"reflect"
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
