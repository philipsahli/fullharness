package app

import (
	"context"
	"reflect"
	"slices"
	"sync"
	"time"

	"github.com/philipsahli/fullharness/internal/autopilot"
	"github.com/philipsahli/fullharness/internal/project"
	"github.com/philipsahli/fullharness/internal/session"
	"github.com/philipsahli/fullharness/internal/tracker"
)

// The kinds of Inbox item: "Merge PR #N", "Conflicts with main", "Close
// Spec #N" and "#N has a branch but no Session".
const (
	itemMerge     = "merge"
	itemConflict  = "conflict"
	itemCloseSpec = "closeSpec"
	itemNoSession = "noSession"
)

// prItem is an Inbox item fh works out for a Ticket's PR or for a Spec
// (ADR-0016), as the UI gets it. fh works these out from the tracker, the
// Autopilot history and the Sessions, like the Autopilot status
// (ADR-0013); the UI only draws them.
type prItem struct {
	Kind         string `json:"kind"` // itemMerge, itemConflict, itemCloseSpec or itemNoSession
	Project      string `json:"project"`
	Feature      string `json:"feature"`
	FeatureTitle string `json:"featureTitle"`

	// A Merge PR #N and a Conflicts with main item name their Ticket and
	// their PR; a #N has a branch but no Session item its Ticket and
	// Branch.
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
	// Starts, on a Conflicts with main item: Ask the Agent to fix starts a
	// new Session with the Agent of this name, because no Session runs in
	// the Worktree on the PR's branch. Empty: the turn goes to Session. On
	// a #N has a branch but no Session item: the Agent Resume starts.
	Starts string `json:"starts,omitempty"`
	// Held, on a Conflicts with main item: the PR's branch is checked out
	// in this Worktree, which fh didn't create, so Ask the Agent to fix
	// starts a Session there only when the user picks it (#645).
	Held string `json:"held,omitempty"`
	// Worktree, on a #N has a branch but no Session item, is the Worktree
	// the branch is checked out in; empty: Resume creates one on it.
	// AgentWorktree: that is an Agent worktree, where fh starts no
	// Session, so the item offers no Resume (ADR-0017).
	Worktree      string `json:"worktree,omitempty"`
	AgentWorktree bool   `json:"agentWorktree,omitempty"`
	// NoDiscard, on a #N has a branch but no Session item, is why fh won't
	// discard the branch; the item shows it in place of Discard branch.
	NoDiscard *noDiscard `json:"noDiscard,omitempty"`
	// Tried, on a Conflicts with main item: Autopilot sent its rebase
	// turns, the PR still conflicts, and Autopilot stops here.
	Tried bool `json:"tried,omitempty"`

	// A Close Spec #N item names its Spec: Ref as the Feature has it, and
	// URL to open it in its tracker, if it has one.
	Ref string `json:"ref,omitempty"`
	URL string `json:"url,omitempty"`
	// Tickets are the Spec's Tickets, all closed.
	Tickets []itemTicket `json:"tickets,omitempty"`
	// Retro: once the Spec is closed, the retro is Autopilot's next step
	// (retroNext), so the item says that closing starts it.
	Retro bool `json:"retro,omitempty"`

	// WaitingSince is when the item began to wait for the user (#710,
	// itemWait); it stays across a restart.
	WaitingSince time.Time `json:"waitingSince,omitzero"`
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
	// fixing are the PRs whose conflicts the Agent is fixing: they have
	// no item, and their Ticket row says so.
	fixing []prFix
}

func newPRItems() *prItems { return &prItems{all: []prItem{}, fixing: []prFix{}} }

// Fixing are the PRs whose conflicts the Agent is fixing; never nil.
func (s *prItems) Fixing() []prFix {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.fixing
}

// List is the last items worked out; never nil.
func (s *prItems) List() []prItem {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.all
}

// set keeps next and fixing and reports whether either differs from what
// was there before.
func (s *prItems) set(next []prItem, fixing []prFix) (changed bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if reflect.DeepEqual(s.all, next) && slices.Equal(s.fixing, fixing) {
		return false
	}
	s.all, s.fixing = next, fixing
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
// Merge items. Conflicts with main: one for each Open, non-Draft Ticket PR
// that conflicts with main, whatever its checks say, in place of its Merge
// item. Autopilot's own PR gets it only once Autopilot's rebase turns
// left it conflicting (autopilotAsksFirst). While the Agent works on Ask the Agent to fix, the PR has no item
// and is in fixing instead; so is a conflicting PR of no Ticket then.
//
// It reads the board the Autopilot statuses read just before (boards.kept)
// and so adds no `gh pr list` of its own. With no such read, the Project
// keeps its prev items, as the Autopilot statuses do. A local markdown
// board needs gh only for its PRs: without that read the Project keeps
// its prev PR items, and its Close Spec items come from the files.
//
// Each item carries when it began to wait (waitStarts.items); only a
// Project whose board and PRs were both read forgets the waits it no
// longer lists.
func (m merger) items(ctx context.Context, sessions []session.Summary, prev []prItem, prevFixing []prFix) (out []prItem, fixing []prFix) {
	out, fixing = []prItem{}, []prFix{}
	read := map[string]bool{}
	defer func() { out = m.waits.items(out, read) }()
	for _, p := range m.reg.List() {
		if p.Missing {
			continue
		}
		board, prs, hasBoard, hasPRs := m.boards.kept(p.Path)
		read[p.Path] = hasBoard && hasPRs
		if !hasBoard || !hasPRs {
			for _, it := range prev {
				if it.Project == p.Path && (!hasBoard || it.Kind != itemCloseSpec) {
					out = append(out, it)
				}
			}
			fixing = append(fixing, slices.DeleteFunc(slices.Clone(prevFixing), func(x prFix) bool { return x.Project != p.Path })...)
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
					if reason, _ := holdFix(pr); reason == "" {
						switch {
						case m.fixing(p.Path, pr, sessions):
							fixing = append(fixing, prFix{Project: p.Path, Number: pr.Number})
						case m.autopilotAsksFirst(p, f, t, pr, sessions):
							// The item comes at Autopilot's Stop point.
						default:
							out = append(out, m.conflictItem(p, f, t, pr, sessions))
						}
						continue
					}
					m.fixes.forget(prFix{Project: p.Path, Number: pr.Number}, sessions)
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
		// Without the PRs, a branch with an open PR would look like one
		// with no Session: the Project keeps its prev items (above).
		if hasPRs {
			out = append(out, m.noSessionItems(p, board.Features, prs, sessions)...)
		}
		// A PR of no Ticket has no item, but the Session header offers Ask
		// the Agent to fix for it and says when the Agent works on it.
		for _, pr := range prs {
			key := prFix{Project: p.Path, Number: pr.Number}
			switch reason, _ := holdFix(pr); {
			case seen[pr.Number]:
			case reason != "":
				m.fixes.forget(key, sessions)
			case m.fixing(p.Path, pr, sessions):
				fixing = append(fixing, key)
			}
		}
	}
	return out, fixing
}

// noSessionItems are the #N has a branch but no Session items of p (#564,
// ADR-0017): one for each Branch with no Session that Autopilot won't
// resume by itself. It reads the runner's own check (NoSessions), as the
// Autopilot status does, so the item and Autopilot's resume can't both
// claim a branch, and neither can miss one.
func (m merger) noSessionItems(p project.Project, features []tracker.Feature, prs []tracker.PR, sessions []session.Summary) []prItem {
	// Stage and Linked come from the Sessions' links, as on the Board.
	tracker.Derive(features, m.links(p.Path))
	waits := m.waitsForUser(p, features)
	var out []prItem
	for _, f := range features {
		for _, b := range m.pilot.NoSessions(p.Path, f, sessions) {
			if resumesItself(p, f, b, m.pilot.Resumed(p.Path, b), waits[f.ID]) {
				continue
			}
			it := prItem{Kind: itemNoSession, Project: p.Path, Feature: f.ID, FeatureTitle: f.Title,
				Ticket: b.Ticket, Branch: b.Branch, AgentWorktree: b.Agent, Starts: projectAgent(p)}
			if i := slices.IndexFunc(f.Tickets, func(t tracker.Ticket) bool { return t.Number == b.Ticket }); i >= 0 {
				it.TicketTitle = f.Tickets[i].Title
			}
			if a, ok := m.sessions.start.Agent(it.Starts); ok {
				it.Starts = a.Name
			}
			for _, w := range p.Worktrees {
				if w.Branch == b.Branch && !w.Missing {
					it.Worktree = w.Path
				}
			}
			it.NoDiscard = whyNoDiscard(p, b.Branch, prs)
			out = append(out, it)
		}
	}
	return out
}

// resumesItself reports whether Autopilot resumes b of f by itself: f is
// in Now, the Project has Autopilot on, the branch is in no Agent
// worktree, Autopilot has not resumed it at this head yet (resumed), and
// f doesn't wait for the user (waits, waitsForUser). This is stepFeature's
// case for a Branch with no Session; the item is there in every other
// case. A turn that still runs, of f or in the way of a free turn slot, is
// not waits: Autopilot resumes once that turn ends. Nor is another
// Feature's Stop point (#351), nor a paused Project: fh updates, which
// takes moments, and Resume refuses meanwhile.
func resumesItself(p project.Project, f tracker.Feature, b autopilot.NoSession, resumed, waits bool) bool {
	return p.Autopilot && f.Roadmap == tracker.RoadmapNow && !b.Agent && !resumed && !waits
}

// waitsForUser is the set of p's Features where Autopilot waits for the
// user, on the board features: the Feature's turn ended at a Stop point or
// its Session exited (autopilot.Runner.WaitsForUser).
func (m merger) waitsForUser(p project.Project, features []tracker.Feature) map[string]bool {
	return m.pilot.WaitsForUser(p.Path, func() ([]tracker.Feature, bool) { return features, true })
}

// conflictItem is the Conflicts with main item of pr, the PR of f's
// Ticket t. Starts says what the button does, as askFix would do it now.
func (m merger) conflictItem(p project.Project, f tracker.Feature, t tracker.Ticket, pr tracker.PR, sessions []session.Summary) prItem {
	it := prItem{Kind: itemConflict, Project: p.Path, Feature: f.ID, FeatureTitle: f.Title,
		Ticket: t.Number, TicketTitle: t.Title, PR: pr.Record(), Branch: pr.HeadRefName}
	it.Session, it.Autopilot = m.sessionOf(p.Path, f.ID, t.Number, pr.HeadRefName, sessions)
	_, it.Tried = m.pilot.ConflictStop(p.Path, f.ID, t.Number)
	live, _, _ := branchSessions(p, pr.HeadRefName, sessions)
	if live == "" {
		it.Held = agentWorktreeOn(p, pr.HeadRefName)
	}
	if live == "" && it.Held == "" {
		it.Starts = projectAgent(p)
		if a, ok := m.sessions.start.Agent(it.Starts); ok {
			it.Starts = a.Name
		}
	}
	return it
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
