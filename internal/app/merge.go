package app

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"slices"
	"strconv"

	"github.com/philipsahli/fullharness/internal/autopilot"
	"github.com/philipsahli/fullharness/internal/project"
	"github.com/philipsahli/fullharness/internal/server"
	"github.com/philipsahli/fullharness/internal/session"
	"github.com/philipsahli/fullharness/internal/tracker"
)

// Why fh holds Merge back for a PR (ADR-0016), as the API names it.
const (
	holdState  = "state"             // not Open, or a Draft
	holdChecks = "checks"            // checks running, failed, or none
	holdScreen = "screenshot-review" // a Ticket PR that changes a screen, before Looks good
	holdHead   = "head"              // the PR moved since the dialog read it
	holdMethod = "method"            // the repo's merge methods changed since the dialog read them
	holdBehind = "behind"            // behind main: Update branch shows in place of Merge
	holdDirty  = "conflicts"         // conflicts with main: Ask the Agent to fix shows
	// holdNoConflict: Ask the Agent to fix, for a PR that doesn't conflict.
	holdNoConflict = "no-conflict"
	// holdFixing: Ask the Agent to fix, while the Agent works on an earlier ask.
	holdFixing = "fixing"
	// holdUpToDate: Update branch, for a PR that is not behind main.
	holdUpToDate = "up-to-date"
	// holdUnknown: fh can't tell yet whether the gates hold (gh or the
	// board can't be read), so it shows no Merge rather than guess.
	holdUnknown = "unknown"
)

// merger merges PRs from the Ticket row, the Session's Worktree panel and
// the Inbox item Merge PR #N (#290, #292, ADR-0016).
type merger struct {
	reg        *project.Registry
	boards     *boards
	changes    *prChanges
	pilot      *autopilot.Runner
	background func(func(context.Context))
	// changed runs after a merge: the PR's Inbox item goes at once.
	changed func()
	// sessions and fixes are for Ask the Agent to fix (conflict_fix.go).
	sessions sessionDeps
	fixes    *conflictFixes
	// waits keeps when each PR item began to wait (items).
	waits *waitStarts
}

// links are the Sessions' links to project's Tickets and Features, for
// tracker.Derive.
func (m merger) links(project string) []tracker.Link { return m.sessions.sessions.Links(project) }

// sessionList is every Session's summary.
func (m merger) sessionList() []session.Summary { return m.sessions.sessions.List() }

// hold says why fh won't merge pr in p, with a message for the user;
// reason is "" when it would. fresh reads the PR's changed files past the
// cache, as the merge itself does.
func (m merger) hold(ctx context.Context, p project.Project, pr tracker.PR, fresh bool) (reason, msg string) {
	if reason, msg = holdPR(pr); reason != "" {
		return reason, msg
	}
	feature, t, ok, read := m.ticketOf(p.Path, pr.Number)
	switch {
	case !read:
		// An unread board can't say whether this is a Ticket PR, which
		// Screenshot review may hold back.
		return holdUnknown, "fh can't read this Project's board to tell whether PR #" + strconv.Itoa(pr.Number) + " is a Ticket's"
	case !ok:
		return "", "" // Screenshot review is for Ticket PRs only
	}
	return m.holdScreen(ctx, p, pr, feature, t.Number, fresh)
}

// holdPR holds back a PR that is not Open, is a Draft, whose checks
// didn't all pass, or that conflicts with main or is behind it.
func holdPR(pr tracker.PR) (reason, msg string) {
	name := "PR #" + strconv.Itoa(pr.Number)
	rec := pr.Record()
	switch {
	case rec.State == tracker.PRDraft:
		return holdState, name + " is a Draft"
	case rec.State != tracker.PROpen:
		return holdState, name + " is " + rec.State
	case rec.Merge == tracker.MergeDirty:
		// Before the checks: GitHub starts none on a branch that conflicts.
		return holdDirty, name + " conflicts with main"
	case rec.Merge == tracker.MergeUpdated:
		// Also while GitHub still shows the old head with its passed checks.
		return holdChecks, name + "'s branch was updated: Merge shows again once the new checks pass"
	case rec.Checks == tracker.ChecksRunning:
		return holdChecks, name + "'s checks are still running"
	case rec.Checks == tracker.ChecksFailed:
		return holdChecks, name + " has a failed check"
	case rec.Checks == "":
		return holdChecks, name + " has no checks, so none passed"
	case rec.Merge == tracker.MergeBehind:
		return holdBehind, name + " is behind main: update its branch first"
	}
	return "", ""
}

// holdUpdate says why fh won't update pr's branch; reason is "" when it
// would. Update branch shows in place of Merge (ADR-0016), so it has
// Merge's rules for the PR itself, and the PR must be behind main.
// Screenshot review doesn't hold it back: an update merges nothing.
func holdUpdate(pr tracker.PR) (reason, msg string) {
	switch reason, msg = holdPR(pr); reason {
	case holdBehind:
		return "", ""
	case "":
		return holdUpToDate, "PR #" + strconv.Itoa(pr.Number) + " is not behind main"
	}
	return reason, msg
}

// inboxPR: pr gets a Merge PR #N item when Screenshot review doesn't hold
// it back. That is a PR fh would merge, one that is behind main (the item
// offers Update branch), and one fh updated whose new checks haven't
// finished (the item waits with it, so Merge comes back in the same
// place).
func inboxPR(pr tracker.PR) bool {
	reason, _ := holdPR(pr)
	return reason == "" || reason == holdBehind || pr.Record().Merge == tracker.MergeUpdated
}

// holdScreen holds back pr, the PR of feature's Ticket ticket, when it
// changes a screen and the user hasn't said Looks good (ADR-0016).
func (m merger) holdScreen(ctx context.Context, p project.Project, pr tracker.PR, feature, ticket string, fresh bool) (reason, msg string) {
	name := "PR #" + strconv.Itoa(pr.Number)
	var changed tracker.PR
	if fresh {
		var err error
		if changed, err = tracker.FetchPRChanges(ctx, p.Path, pr.Number); err != nil {
			return holdUnknown, "fh can't tell whether " + name + " changes a screen: " + err.Error()
		}
	} else {
		var ok bool
		if changed, ok = m.changes.read(ctx, p.Path, pr.Number); !ok {
			return holdUnknown, "fh can't tell yet whether " + name + " changes a screen"
		}
	}
	if changed.ChangesScreen(p.ScreenPaths()) && !m.lookedGood(p.Path, feature, ticket) {
		return holdScreen, name + " changes a screen: Merge shows after Looks good at Screenshot review"
	}
	return "", ""
}

// ticketOf is the Feature and Ticket whose PRs include PR n, from the
// cached board; ok is false for a PR of no Ticket. read is false when the
// Project has a tracker whose board fh can't read now (gh failed), so it
// can't tell; a Project with no tracker has no Tickets.
func (m merger) ticketOf(repo string, n int) (feature string, ticket tracker.Ticket, ok, read bool) {
	board, read := m.boards.read(repo, false)
	if !read {
		kind, _ := tracker.Detect(repo)
		return "", tracker.Ticket{}, false, kind != tracker.KindGitHub && kind != tracker.KindLocal
	}
	for _, f := range board.Features {
		for _, t := range f.Tickets {
			if slices.ContainsFunc(t.PRs, func(r tracker.PRRecord) bool { return r.Number == n }) {
				return f.ID, t, true, true
			}
		}
	}
	return "", tracker.Ticket{}, false, true
}

// blocks are the open Tickets of feature that wait for Ticket number: they
// can't become Startable while it is open. Never nil.
func (m merger) blocks(repo, feature, number string) []string {
	out := []string{}
	board, _ := m.boards.read(repo, false) // unread: no Features, so none
	for _, f := range board.Features {
		if f.ID != feature {
			continue
		}
		for _, t := range f.Tickets {
			if !t.Closed && slices.ContainsFunc(t.Blockers, func(b tracker.Blocker) bool { return b.Number == number }) {
				out = append(out, t.Number)
			}
		}
	}
	return out
}

// alsoClose: merging pr leaves its Ticket t open, so the Merge dialog
// offers Also close (#291, ADR-0016).
func alsoClose(pr tracker.PR, t tracker.Ticket) bool {
	return !t.Closed && !pr.ClosesTicket(t)
}

// lookedGood: the user's latest answer at the Ticket's Screenshot review
// is Looks good, not a later Request changes.
func (m merger) lookedGood(repo, feature, ticket string) bool {
	good, ok := m.pilot.AnsweredAt(repo, feature, ticket, autopilot.AnswerLooksGood)
	changes, asked := m.pilot.AnsweredAt(repo, feature, ticket, autopilot.AnswerRequestChanges)
	return ok && (!asked || good.After(changes))
}

// find is PR n among prs.
func find(prs []tracker.PR, n int) (tracker.PR, bool) {
	i := slices.IndexFunc(prs, func(p tracker.PR) bool { return p.Number == n })
	if i < 0 {
		return tracker.PR{}, false
	}
	return prs[i], true
}

// ghMessage is err as the user reads it: gh's own stderr when gh failed.
func ghMessage(err error) string {
	if ge := (*tracker.GhError)(nil); errors.As(err, &ge) {
		return ge.Stderr
	}
	return err.Error()
}

func writeHold(w http.ResponseWriter, reason, msg string) {
	server.WriteErrorWith(w, http.StatusConflict, msg, map[string]any{"reason": reason})
}

func registerMergeRoutes(srv *server.Server, m merger) {
	// What the Merge dialog shows for PR number: the method, the checks
	// and the head commit fh merges. A PR fh won't merge answers 409 with
	// the reason, so the UI shows no Merge button for it.
	srv.Handle("GET /api/prs/merge", func(w http.ResponseWriter, r *http.Request) {
		p, ok := m.reg.Get(r.URL.Query().Get("project"))
		if !ok {
			server.WriteError(w, http.StatusNotFound, "no such Project")
			return
		}
		n, err := strconv.Atoi(r.URL.Query().Get("number"))
		if err != nil {
			server.WriteError(w, http.StatusBadRequest, "send ?project=…&number=<PR number>")
			return
		}
		prs, ok := m.boards.prs(r.Context(), p.Path)
		if !ok {
			server.WriteError(w, http.StatusBadGateway, "fh can't read this Project's PRs")
			return
		}
		pr, ok := find(prs, n)
		if !ok {
			server.WriteError(w, http.StatusNotFound, "no PR #"+strconv.Itoa(n))
			return
		}
		if reason, msg := m.hold(r.Context(), p, pr, false); reason != "" {
			writeHold(w, reason, msg)
			return
		}
		allowed, err := tracker.MergeMethods(r.Context(), p.Path)
		if err != nil {
			server.WriteError(w, http.StatusBadGateway, err.Error())
			return
		}
		out := map[string]any{"number": pr.Number, "title": pr.Title, "branch": pr.HeadRefName,
			"head": pr.HeadRefOid, "method": allowed[0], "allowed": allowed, "checks": pr.CheckResults()}
		if feature, t, ok, _ := m.ticketOf(p.Path, n); ok {
			out["ticket"] = t.Number
			out["looksGood"] = m.lookedGood(p.Path, feature, t.Number)
			// closesTicket: the dialog says "Merging closes #N". alsoClose:
			// it warns and shows the ticked Also close box. Neither for a
			// Ticket that is closed already.
			out["closesTicket"] = !t.Closed && pr.ClosesTicket(t)
			out["alsoClose"] = alsoClose(pr, t)
			// What the box does depends on the tracker: gh issue close, or
			// the Ticket file's Status line.
			out["tracker"], _ = tracker.Detect(p.Path)
			out["blocks"] = m.blocks(p.Path, feature, t.Number)
		}
		server.WriteJSON(w, http.StatusOK, out)
	})

	// Merge PR number at head with method, the commit and method the
	// dialog showed. fh reads the
	// PR again first and refuses, without calling gh pr merge, unless it
	// still qualifies. After a merge it steps the Project's Autopilot at
	// once; it removes no Worktree and closes no Session by itself.
	// closeTicket is the dialog's ticked Also close box: after the merge fh
	// closes the PR's Ticket, unless the merge closes it anyway. The answer
	// names the Ticket in "closed"; a close that failed leaves the PR merged
	// and comes back as "closeError", gh's message unchanged.
	srv.Handle("POST /api/prs/merge", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Project string `json:"project"`
			Number  int    `json:"number"`
			Head    string `json:"head"`
			Method  string `json:"method"`
			// CloseTicket: the dialog's Also close box is ticked.
			CloseTicket bool `json:"closeTicket"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.Project == "" || req.Number == 0 || req.Head == "" || req.Method == "" {
			server.WriteError(w, http.StatusBadRequest, `send {"project": "…", "number": <PR number>, "head": "<head commit>", "method": "squash|merge|rebase"}`)
			return
		}
		logAbout(w, req.Project, slog.Int("pr", req.Number))
		p, ok := m.reg.Get(req.Project)
		if !ok {
			server.WriteError(w, http.StatusNotFound, "no such Project")
			return
		}
		// The write runs to the end even if the tab goes away (#215).
		ctx := context.WithoutCancel(r.Context())
		prs, err := tracker.FetchPRs(ctx, p.Path)
		if err != nil {
			server.WriteError(w, http.StatusBadGateway, err.Error())
			return
		}
		pr, ok := find(prs, req.Number)
		if !ok {
			server.WriteError(w, http.StatusNotFound, "no PR #"+strconv.Itoa(req.Number))
			return
		}
		if reason, msg := m.hold(ctx, p, pr, true); reason != "" {
			writeHold(w, reason, msg)
			return
		}
		if pr.HeadRefOid != req.Head {
			writeHold(w, holdHead, "PR #"+strconv.Itoa(pr.Number)+" has new commits since fh read it: open Merge again")
			return
		}
		allowed, err := tracker.MergeMethods(ctx, p.Path)
		if err == nil && allowed[0] != req.Method {
			writeHold(w, holdMethod, "the repo's merge methods changed since fh read them: open Merge again")
			return
		}
		method := req.Method
		if err == nil {
			err = tracker.MergePR(ctx, p.Path, pr.Number, method, pr.HeadRefOid)
		}
		switch {
		case errors.Is(err, tracker.ErrNoWrites):
			server.WriteError(w, http.StatusBadRequest, err.Error())
			return
		case err != nil:
			// A failed merge shows gh's message unchanged (ADR-0016).
			server.WriteError(w, http.StatusBadGateway, ghMessage(err))
			return
		}
		out := map[string]any{"method": method, "head": pr.HeadRefOid, "branch": pr.HeadRefName}
		// The board read before the merge names the Ticket; the close runs
		// before the caches are read again, so they show it closed.
		if _, t, ok, _ := m.ticketOf(p.Path, pr.Number); ok && req.CloseTicket && alsoClose(pr, t) {
			if err := tracker.CloseTicket(ctx, p.Path, t.Ref, pr.Number); err != nil {
				out["closeError"] = ghMessage(err)
			} else {
				logAbout(w, req.Project, slog.Int("pr", pr.Number), slog.String("issue", t.Ref))
				out["closed"] = t.Number
			}
		}
		m.boards.expire(p.Path)
		// The Worktrees show the merged PR before the answer, so "Close
		// Session and remove Worktree" right after finds the branch merged.
		if prs, ok := m.boards.prs(ctx, p.Path); ok {
			m.reg.SetPRs(p.Path, prs)
		} else {
			m.reg.FetchPRs(p.Path)
		}
		server.WriteJSON(w, http.StatusOK, out)
		m.changed()
		stepAtOnce(m.reg, m.pilot, m.background, p.Path)
	})

	// Update branch for PR number, which is behind main: one click, no
	// dialog (ADR-0016). fh reads the PR again first and refuses, without
	// calling gh pr update-branch, unless it is still Open, not a Draft,
	// its checks passed and it is behind. gh adds a merge commit. A
	// failure answers with gh's message unchanged.
	srv.Handle("POST /api/prs/update-branch", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Project string `json:"project"`
			Number  int    `json:"number"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.Project == "" || req.Number == 0 {
			server.WriteError(w, http.StatusBadRequest, `send {"project": "…", "number": <PR number>}`)
			return
		}
		logAbout(w, req.Project, slog.Int("pr", req.Number))
		p, ok := m.reg.Get(req.Project)
		if !ok {
			server.WriteError(w, http.StatusNotFound, "no such Project")
			return
		}
		// The write runs to the end even if the tab goes away (#215).
		ctx := context.WithoutCancel(r.Context())
		prs, err := tracker.FetchPRs(ctx, p.Path)
		if err != nil {
			server.WriteError(w, http.StatusBadGateway, err.Error())
			return
		}
		pr, ok := find(prs, req.Number)
		if !ok {
			server.WriteError(w, http.StatusNotFound, "no PR #"+strconv.Itoa(req.Number))
			return
		}
		if reason, msg := holdUpdate(pr); reason != "" {
			writeHold(w, reason, msg)
			return
		}
		switch err := m.updateBranch(ctx, p, pr); {
		case errors.Is(err, tracker.ErrNoWrites):
			server.WriteError(w, http.StatusBadRequest, err.Error())
			return
		case err != nil:
			server.WriteError(w, http.StatusBadGateway, ghMessage(err))
			return
		}
		server.WriteJSON(w, http.StatusOK, map[string]any{"branch": pr.HeadRefName})
	})
}

// updateBranch runs Update branch on pr, which the caller read just
// before and found only behind (holdUpdate). Then the Worktrees show the
// updated PR, and its Inbox item shows the running checks at once.
// Autopilot has nothing to do until they pass, so fh doesn't step it.
func (m merger) updateBranch(ctx context.Context, p project.Project, pr tracker.PR) error {
	if err := tracker.UpdateBranch(ctx, p.Path, pr); err != nil {
		return err
	}
	m.boards.expire(p.Path)
	if prs, ok := m.boards.prs(ctx, p.Path); ok {
		m.reg.SetPRs(p.Path, prs)
	} else {
		m.reg.FetchPRs(p.Path)
	}
	m.changed()
	return nil
}

// ownPR reports whether pr, as fh has it, is Autopilot's PR of feature's
// Ticket ticket: a PR on the Ticket's own branch, where Autopilot starts
// the Ticket's Sessions, unless the Session there now is one the user
// started (sessionOf). A PR someone opened for the Ticket from another
// branch is theirs.
func (m merger) ownPR(repo, feature, ticket string, pr tracker.PR, sessions []session.Summary) bool {
	if _, t, ok, _ := m.ticketOf(repo, pr.Number); !ok || t.Number != ticket || t.Branch != pr.HeadRefName {
		return false
	}
	_, auto := m.sessionOf(repo, feature, ticket, pr.HeadRefName, sessions)
	return auto
}

// updateOwn is Autopilot's Update branch (autopilot.Deps.UpdateBranch) on
// PR n of feature's Ticket ticket in repo. It updates only a PR that is
// Autopilot's and that, read again from gh, is still only behind main:
// the button's own rule. Autopilot's is a PR on the Ticket's own branch,
// where Autopilot starts the Ticket's Sessions, unless the Session there
// now is one the user started (sessionOf, as the PR's Inbox item says
// it). A PR someone opened for the Ticket from another branch is theirs.
// These checks read the PRs and the board fh has, so a PR that is not
// Autopilot's costs no gh call at every look.
func (m merger) updateOwn(ctx context.Context, sessions []session.Summary, repo, feature, ticket string, n int) (updated bool, err error) {
	p, ok := m.reg.Get(repo)
	if !ok {
		return false, nil
	}
	known, ok := m.boards.prs(ctx, p.Path)
	if !ok {
		return false, nil // gh can't be read now: the next look tries again
	}
	pr, ok := find(known, n)
	if !ok {
		return false, nil
	}
	if !m.ownPR(p.Path, feature, ticket, pr, sessions) {
		return false, nil
	}
	prs, err := tracker.FetchPRs(ctx, p.Path)
	if err != nil {
		return false, err
	}
	if pr, ok = find(prs, n); !ok {
		return false, nil
	}
	if reason, _ := holdUpdate(pr); reason != "" {
		return false, nil
	}
	return true, m.updateBranch(ctx, p, pr)
}
