package app

import (
	"context"
	"reflect"
	"slices"
	"sync"

	"github.com/philipsahli/fullharness/internal/autopilot"
	"github.com/philipsahli/fullharness/internal/project"
	"github.com/philipsahli/fullharness/internal/session"
	"github.com/philipsahli/fullharness/internal/tracker"
)

// The kinds of Inbox item: "Merge PR #N" and "Close Spec #N".
const (
	itemMerge     = "merge"
	itemCloseSpec = "closeSpec"
)

// prItem is an Inbox item fh works out for a Ticket's PR or for a Spec
// (ADR-0016), as the UI gets it. fh works these out from the tracker, the
// Autopilot history and the Sessions, like the Autopilot status
// (ADR-0013); the UI only draws them.
type prItem struct {
	Kind         string `json:"kind"` // itemMerge or itemCloseSpec
	Project      string `json:"project"`
	Feature      string `json:"feature"`
	FeatureTitle string `json:"featureTitle"`

	// A Merge PR #N item names its Ticket and its PR.
	Ticket      string `json:"ticket,omitempty"`
	TicketTitle string `json:"ticketTitle,omitempty"`
	// PR, Branch and Checks are the PR as the item shows it. PR.Merge says
	// what the item offers: Merge, Update branch (behind), or nothing
	// while the checks of an update run (updated).
	PR     tracker.PRRecord      `json:"pr,omitzero"`
	Branch string                `json:"branch,omitempty"`
	Checks []tracker.CheckResult `json:"checks,omitempty"`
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

	// A Close Spec #N item names its Spec: Ref as the Feature has it, and
	// URL to open it in its tracker, if it has one.
	Ref string `json:"ref,omitempty"`
	URL string `json:"url,omitempty"`
	// Tickets are the Spec's Tickets, all closed.
	Tickets []itemTicket `json:"tickets,omitempty"`
	// Retro: once the Spec is closed, the retro is Autopilot's next step
	// (retroNext), so the item says that closing starts it.
	Retro bool `json:"retro,omitempty"`
}

// itemTicket is a closed Ticket in a Close Spec #N item, with its merged
// PRs.
type itemTicket struct {
	Number string `json:"number"`
	Title  string `json:"title"`
	Merged []int  `json:"merged"`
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

// dropCloseSpec takes out the Close Spec #N item of feature and returns
// the items left; changed is false when there was none. fh closed that
// Spec itself, so the item goes without a new read of the tracker: when
// that read fails, the Project keeps the items it had (items).
func (s *prItems) dropCloseSpec(project, feature string) (left []prItem, changed bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	left = slices.DeleteFunc(slices.Clone(s.all), func(it prItem) bool {
		return it.Kind == itemCloseSpec && it.Project == project && it.Feature == feature
	})
	if len(left) == len(s.all) {
		return s.all, false
	}
	s.all = left
	return left, true
}

// items are the Inbox items of every Project. Merge PR #N: one for each PR
// of a Ticket that fh would merge now (hold's rules), also one opened by
// hand. The item is also there, with Update branch in place of Merge,
// while the PR is behind main, and it stays while the checks of that
// update run (inboxPR). A PR of no Ticket gets none. Close Spec #N: one
// for each Spec fh would close now (whyNotClosable), after the Feature's
// Merge items.
//
// It reads the board the Autopilot statuses read just before (boards.kept)
// and so adds no `gh pr list` of its own. With no such read, the Project
// keeps its prev items, as the Autopilot statuses do. A local markdown
// board needs gh only for its PRs: without that read the Project keeps
// its prev Merge items, and its Close Spec items come from the files.
func (m merger) items(ctx context.Context, sessions []session.Summary, prev []prItem) []prItem {
	out := []prItem{}
	for _, p := range m.reg.List() {
		if p.Missing {
			continue
		}
		board, prs, hasBoard, hasPRs := m.boards.kept(p.Path)
		if !hasBoard || !hasPRs {
			for _, it := range prev {
				if it.Project == p.Path && (!hasBoard || it.Kind == itemMerge) {
					out = append(out, it)
				}
			}
		}
		if !hasBoard {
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
			if whyNotClosable(f) == "" {
				out = append(out, m.closeSpecItem(p, f))
			}
		}
	}
	return out
}

// closeSpecItem is the Close Spec #N item of f, whose Tickets are all
// closed.
func (m merger) closeSpecItem(p project.Project, f tracker.Feature) prItem {
	it := prItem{Kind: itemCloseSpec, Project: p.Path, Feature: f.ID, FeatureTitle: f.Title, Ref: f.Ref, URL: f.URL}
	for _, t := range f.Tickets {
		it.Tickets = append(it.Tickets, itemTicket{Number: t.Number, Title: t.Title, Merged: mergedOf(t)})
	}
	it.Retro, _ = retroNext(m.reg, m.pilot, p, f)
	return it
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
