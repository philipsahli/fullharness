package app

import (
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strconv"

	"github.com/philipsahli/fullharness/internal/autopilot"
	"github.com/philipsahli/fullharness/internal/project"
	"github.com/philipsahli/fullharness/internal/server"
	"github.com/philipsahli/fullharness/internal/session"
	"github.com/philipsahli/fullharness/internal/tracker"
	"github.com/philipsahli/fullharness/internal/worktree"
)

// Why fh refuses Discard branch (#565, ADR-0017). holdAgentWorktree is
// Ask the Agent to fix's reason, reused.
const (
	holdOpenPR      = "open-pr"
	holdUncommitted = "uncommitted"
	holdMainTree    = "main-tree"
	holdLocked      = "locked"
	// holdMoved: the branch has a commit the dialog didn't list.
	holdMoved = "moved"
	// holdSession: a Session in the branch's Worktree is Starting or
	// Working, or another removal of it is under way.
	holdSession = "session"
	// holdSessions: the Sessions in the branch's Worktree aren't the ones
	// the dialog named; the answer lists them as they are now. Like
	// holdMoved, it asks the user to look again rather than holding.
	holdSessions = "sessions"
)

// errMoved is the discard's own check failing: the branch is no longer at
// the head the dialog showed.
var errMoved = errors.New("the branch moved since the dialog")

// noDiscard is why a Branch with no Session can't be discarded: the item
// shows it in place of Discard branch, and the route refuses with it.
type noDiscard struct {
	Reason  string `json:"reason"`
	Message string `json:"message"`
}

// whyNoDiscard says why fh won't discard branch in p, or nil when it
// would: an open PR among prs uses it, or its Worktree is the main tree,
// an Agent worktree, locked, or has uncommitted files. It reads p's
// Worktrees as the registry last read them. An Exited Session in the
// Worktree doesn't hold: Discard closes it, as Remove Worktree does.
func whyNoDiscard(p project.Project, branch string, prs []tracker.PR) *noDiscard {
	for _, pr := range prs {
		if pr.HeadRefName == branch && pr.Unmerged() {
			return &noDiscard{holdOpenPR, "PR #" + strconv.Itoa(pr.Number) + " uses " + branch + ", so fh keeps the branch"}
		}
	}
	for _, w := range p.Worktrees {
		if w.Branch != branch || w.Missing {
			continue
		}
		switch {
		case w.Main:
			return &noDiscard{holdMainTree, branch + " is checked out in the main tree, which fh never removes"}
		case w.Agent:
			return &noDiscard{holdAgentWorktree, branch + " is in an Agent worktree, which fh never removes"}
		case w.Locked:
			return &noDiscard{holdLocked, w.Path + " is locked (git worktree lock), so git won't remove it"}
		case w.Uncommitted > 0:
			return &noDiscard{holdUncommitted, w.Path + " has " + worktree.UncommittedFiles(w.Uncommitted) + ", which Discard would lose"}
		}
	}
	return nil
}

// registerDiscardRoute adds Discard branch, the second button of the "#N
// has a branch but no Session" Inbox item (#565, ADR-0017). Without
// confirm it answers what would be lost: the branch's commits that
// origin/main lacks, and its head. With confirm and that head, it removes
// the branch's Worktree and deletes the local branch, never the one on
// GitHub. Both read the board, the PRs and the Worktrees again first and
// refuse, changing nothing, when an open PR uses the branch, its Worktree
// is the main tree or an Agent worktree or has uncommitted files, or it
// is no Branch with no Session any more. A branch that moved since the
// dialog is refused with the new list. fh then steps the Project's
// Autopilot at once, since the Ticket can be Startable again (not when a
// PR of it is merged, #442).
func registerDiscardRoute(srv *server.Server, m merger, remover worktreeRemover) {
	srv.Handle("POST /api/branches/discard", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Project string `json:"project"`
			Feature string `json:"feature"`
			Ticket  string `json:"ticket"`
			Branch  string `json:"branch"`
			Head    string `json:"head"`
			Confirm bool   `json:"confirm"`
			// Sessions are the IDs of the Exited Sessions in the Worktree
			// that the dialog named, which the discard closes.
			Sessions []string `json:"sessions"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.Project == "" || req.Feature == "" || req.Ticket == "" || req.Branch == "" {
			server.WriteError(w, http.StatusBadRequest, `send {"project": "…", "feature": "…", "ticket": "…", "branch": "…", "head": "…", "confirm": true, "sessions": ["…"]}`)
			return
		}
		logAbout(w, req.Project)
		p, ok := m.reg.Get(req.Project)
		if !ok {
			server.WriteError(w, http.StatusNotFound, "no such Project")
			return
		}
		// A fresh read: a PR opened since the last look must stop the delete.
		board, ok := m.boards.read(p.Path, true)
		if !ok {
			server.WriteError(w, http.StatusBadGateway, "can't read the tracker: "+board.Note)
			return
		}
		var prs []tracker.PR
		if readsGh(board.Tracker, p.Path) {
			if prs, ok = m.boards.prs(r.Context(), p.Path); !ok {
				server.WriteError(w, http.StatusBadGateway, "can't read the PRs from GitHub, so fh can't tell whether a PR uses "+req.Branch)
				return
			}
		}
		// The Worktrees' uncommitted files as git sees them now.
		m.reg.Refresh()
		if p, ok = m.reg.Get(req.Project); !ok {
			server.WriteError(w, http.StatusNotFound, "no such Project")
			return
		}
		if why := whyNoDiscard(p, req.Branch, prs); why != nil {
			writeHold(w, why.Reason, why.Message)
			return
		}
		tracker.Derive(board.Features, m.links(p.Path))
		i := slices.IndexFunc(board.Features, func(f tracker.Feature) bool { return f.ID == req.Feature })
		if i < 0 {
			server.WriteError(w, http.StatusNotFound, "no Feature "+req.Feature)
			return
		}
		f := board.Features[i]
		discarded := false
		// Under the Project's step lock, so Autopilot can't resume the
		// branch while fh deletes it.
		m.pilot.Exclusive(p.Path, func() {
			branches := m.pilot.NoSessions(p.Path, f, m.sessionList())
			j := slices.IndexFunc(branches, func(b autopilot.NoSession) bool { return b.Ticket == req.Ticket && b.Branch == req.Branch })
			if j < 0 {
				writeHold(w, holdNoBranch, "#"+req.Ticket+"'s "+req.Branch+" is no branch without a Session: a Session works on it, a PR is open, or it is merged")
				return
			}
			b := branches[j]
			lost, err := worktree.Lost(p.Path, b.Branch)
			if err != nil {
				server.WriteError(w, http.StatusInternalServerError, err.Error())
				return
			}
			wt := ""
			for _, x := range p.Worktrees {
				if x.Branch == b.Branch && !x.Missing {
					wt = x.Path
				}
			}
			// The Exited Sessions in the Worktree, which Discard closes as
			// Remove Worktree does; a live one would make the branch no
			// Branch with no Session.
			linked := []linkedSession{} // [] rather than null
			if wt != "" {
				linked = linkedSessions(remover.sessions, wt)
			}
			if !req.Confirm {
				server.WriteJSON(w, http.StatusOK, map[string]any{"branch": b.Branch, "worktree": wt, "head": b.Head, "commits": lost, "sessions": linked})
				return
			}
			moved := func() error {
				// Read from git, not the cached head: a commit since must
				// stop the discard before the Worktree goes, or the branch
				// would be left without it.
				if req.Head != b.Head || !worktree.BranchAt(p.Path, b.Branch, req.Head) {
					return errMoved
				}
				return nil
			}
			refuseMoved := func() {
				lost, _ := worktree.Lost(p.Path, b.Branch) // the list as it is now; on an error the dialog shows none
				head, _ := worktree.BranchHead(p.Path, b.Branch)
				server.WriteErrorWith(w, http.StatusConflict, b.Branch+" has commits the dialog didn't list; look again before you discard",
					map[string]any{"reason": holdMoved, "head": head, "commits": lost})
			}
			if moved() != nil {
				refuseMoved()
				return
			}
			if wt != "" {
				// From here no Session can start in the Worktree.
				release, err := remover.sessions.ReserveRemoval(wt, req.Sessions)
				var busy session.BusyError
				switch {
				case errors.As(err, &busy), errors.Is(err, session.ErrRemoving):
					writeHold(w, holdSession, err.Error())
					return
				case errors.Is(err, session.ErrLinked):
					server.WriteErrorWith(w, http.StatusConflict, "the Sessions in "+wt+" changed since the dialog; look again before you discard",
						map[string]any{"reason": holdSessions, "sessions": linkedSessions(remover.sessions, wt)})
					return
				case err != nil:
					server.WriteError(w, http.StatusInternalServerError, err.Error())
					return
				}
				defer release()
				if err := remover.remove(p.Path, wt, req.Sessions, moved); errors.Is(err, errMoved) {
					refuseMoved()
					return
				} else if err != nil {
					server.WriteError(w, http.StatusConflict, err.Error())
					return
				}
			}
			// Only at the head the user saw: a commit made since stays.
			if err := worktree.DeleteBranch(p.Path, b.Branch, b.Head); err != nil {
				server.WriteErrorWith(w, http.StatusConflict, err.Error(), map[string]any{"reason": holdMoved})
				return
			}
			m.sessions.log.Info("branch discarded", "project", p.Path, "feature", f.ID, "ticket", b.Ticket, "branch", b.Branch,
				"head", b.Head, "worktree", wt, "commits", len(lost))
			w.WriteHeader(http.StatusNoContent)
			discarded = true
		})
		if discarded {
			m.reg.Refresh()
			m.changed()
			stepAtOnce(m.reg, m.pilot, m.background, p.Path)
		}
	})
}
