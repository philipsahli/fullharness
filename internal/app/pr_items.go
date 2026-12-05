package app

import (
	"context"
	"reflect"
	"slices"
	"sync"

	"github.com/philipsahli/fullharness/internal/autopilot"
	"github.com/philipsahli/fullharness/internal/session"
	"github.com/philipsahli/fullharness/internal/tracker"
)

// itemMerge is the kind of the Inbox item "Merge PR #N".
const itemMerge = "merge"

// prItem is an Inbox item fh works out for a Ticket's PR (ADR-0016), as
// the UI gets it. fh works these out from the tracker, the Autopilot
// history and the Sessions, like the Autopilot status (ADR-0013); the UI
// only draws them.
type prItem struct {
	Kind         string `json:"kind"` // itemMerge
	Project      string `json:"project"`
	Feature      string `json:"feature"`
	FeatureTitle string `json:"featureTitle"`
	Ticket       string `json:"ticket"`
	TicketTitle  string `json:"ticketTitle"`
	// PR, Branch and Checks are the PR as the item shows it. PR.Merge says
	// what the item offers: Merge, Update branch (behind), or nothing
	// while the checks of an update run (updated).
	PR     tracker.PRRecord      `json:"pr"`
	Branch string                `json:"branch"`
	Checks []tracker.CheckResult `json:"checks"`
	// ClosesTicket: the merge closes the Ticket. AlsoClose: it would leave
	// the Ticket open, so the Merge dialog offers Also close. Neither for
	// a Ticket that is closed already.
	ClosesTicket bool `json:"closesTicket,omitempty"`
	AlsoClose    bool `json:"alsoClose,omitempty"`
	// LooksGood: the user said Looks good at the Ticket's Screenshot review.
	LooksGood bool `json:"looksGood,omitempty"`
	// Session is the Session in the Worktree on the PR's branch, if any.
	Session string `json:"session,omitempty"`
	// Autopilot: the PR is Autopilot's, not one opened by hand.
	Autopilot bool `json:"autopilot,omitempty"`
}

// prItems keeps the last items worked out, for the snapshot: a tab that
// connects never waits on a gh call.
type prItems struct {
	mu  sync.Mutex
	all []prItem
}

func newPRItems() *prItems { return &prItems{all: []prItem{}} }

// List is the last items worked out; never nil.
func (s *prItems) List() []prItem {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.all
}

// set keeps next and reports whether it differs from the items before.
func (s *prItems) set(next []prItem) (changed bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if reflect.DeepEqual(s.all, next) {
		return false
	}
	s.all = next
	return true
}

// items are the Inbox items of every Project: Merge PR #N for each PR of
// a Ticket that fh would merge now (hold's rules), also one opened by
// hand. The item is also there, with Update branch in place of Merge,
// while the PR is behind main, and it stays while the checks of that
// update run (inboxPR). A PR of no Ticket gets none. It reads the board the Autopilot
// statuses read just before (boards.kept) and so adds no `gh pr list` of
// its own. With no such read, the Project keeps its prev items, as the
// Autopilot statuses do.
func (m merger) items(ctx context.Context, sessions []session.Summary, prev []prItem) []prItem {
	out := []prItem{}
	for _, p := range m.reg.List() {
		if p.Missing {
			continue
		}
		board, prs, ok := m.boards.kept(p.Path)
		if !ok {
			for _, it := range prev {
				if it.Project == p.Path {
					out = append(out, it)
				}
			}
			continue
		}
		seen := map[int]bool{} // a PR of two Tickets gets one item, as ticketOf names its Ticket
		for _, f := range board.Features {
			for _, t := range f.Tickets {
				for _, rec := range t.PRs {
					pr, ok := find(prs, rec.Number)
					if !ok || seen[rec.Number] {
						continue
					}
					seen[rec.Number] = true
					if !inboxPR(pr) {
						continue
					}
					switch reason, _ := m.holdScreen(ctx, p, pr, f.ID, t.Number, false); {
					case reason == holdUnknown:
						// gh can't say now whether the PR changes a screen:
						// an item that was there stays until gh answers.
						if i := slices.IndexFunc(prev, func(it prItem) bool { return it.Project == p.Path && it.PR.Number == pr.Number }); i >= 0 {
							out = append(out, prev[i])
						}
						continue
					case reason != "":
						continue
					}
					it := prItem{Kind: itemMerge, Project: p.Path, Feature: f.ID, FeatureTitle: f.Title,
						Ticket: t.Number, TicketTitle: t.Title, PR: pr.Record(), Branch: pr.HeadRefName,
						Checks: pr.CheckResults(), ClosesTicket: !t.Closed && pr.ClosesTicket(t), AlsoClose: alsoClose(pr, t),
						LooksGood: m.lookedGood(p.Path, f.ID, t.Number)}
					it.Session, it.Autopilot = m.sessionOf(p.Path, f.ID, t.Number, pr.HeadRefName, sessions)
					out = append(out, it)
				}
			}
		}
	}
	return out
}

// sessionOf is the Session in repo's Worktree on branch, "" when there is
// none, and whether the PR on that branch is Autopilot's: Autopilot
// started that Session (ADR-0016). With the Session closed, the Autopilot
// history answers: Autopilot ran a skill on the Ticket.
func (m merger) sessionOf(repo, feature, ticket, branch string, sessions []session.Summary) (id string, auto bool) {
	p, _ := m.reg.Get(repo)
	for _, w := range p.Worktrees {
		if w.Branch != branch || w.Main {
			continue
		}
		if i := slices.IndexFunc(sessions, func(s session.Summary) bool { return s.Worktree == w.Path }); i >= 0 {
			return sessions[i].ID, sessions[i].Autopilot
		}
	}
	for _, h := range m.pilot.History(repo) {
		if h.Feature != feature {
			continue
		}
		if slices.ContainsFunc(h.Events, func(e autopilot.Event) bool { return e.Kind == autopilot.KindSkill && e.Ticket == ticket }) {
			return "", true
		}
	}
	return "", false
}
