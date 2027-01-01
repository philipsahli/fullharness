package app

import (
	"encoding/json"
	"errors"
	"net/http"
	"slices"

	"github.com/philipsahli/fullharness/internal/autopilot"
	"github.com/philipsahli/fullharness/internal/server"
	"github.com/philipsahli/fullharness/internal/tracker"
)

// holdNoBranch: fh refuses a Resume because the Ticket has no Branch with
// no Session (any more). A branch in an Agent worktree is refused with
// holdAgentWorktree, the reason Ask the Agent to fix gives (#645).
// holdAutopilotResumes: Autopilot resumes the branch itself (resumesItself),
// so the item is gone and a click on it is refused.
const (
	holdNoBranch         = "no-branch"
	holdAutopilotResumes = "autopilot-resumes"
)

// registerResumeRoute adds Resume, the button of the "#N has a branch but
// no Session" Inbox item (#564, ADR-0017). It reads the board and the
// Sessions again and refuses unless the Ticket still has a Branch with no
// Session outside an Agent worktree, that Autopilot won't resume itself;
// so a second Resume while the first one's Session lives is refused. It
// refuses with 502 when gh can't say which PRs are open: without them, a
// branch with an open PR looks like one with no Session. It checks and
// starts under the runner's lock of the Project (Exclusive), so Autopilot
// can't resume the same branch meanwhile. It starts through startResume,
// the start Autopilot's resume uses, with the Project's Agent; the Session
// is the user's. fh then steps the Project's Autopilot at once.
func registerResumeRoute(srv *server.Server, m merger) {
	srv.Handle("POST /api/branches/resume", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Project string `json:"project"`
			Feature string `json:"feature"`
			Ticket  string `json:"ticket"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.Project == "" || req.Feature == "" || req.Ticket == "" {
			server.WriteError(w, http.StatusBadRequest, `send {"project": "…", "feature": "…", "ticket": "…"}`)
			return
		}
		logAbout(w, req.Project)
		p, ok := m.reg.Get(req.Project)
		if !ok {
			server.WriteError(w, http.StatusNotFound, "no such Project")
			return
		}
		board, ok := m.boards.read(p.Path, false)
		if !ok {
			server.WriteError(w, http.StatusBadGateway, "can't read the tracker: "+board.Note)
			return
		}
		// A local markdown board reads without its PRs when gh fails. The
		// read just made is cached, so this costs no second gh call.
		if readsGh(board.Tracker, p.Path) {
			if _, ok := m.boards.prs(r.Context(), p.Path); !ok {
				server.WriteError(w, http.StatusBadGateway, "can't read the PRs from GitHub, so fh can't tell whether a PR uses #"+req.Ticket+"'s branch")
				return
			}
		}
		tracker.Derive(board.Features, m.links(p.Path))
		i := slices.IndexFunc(board.Features, func(f tracker.Feature) bool { return f.ID == req.Feature })
		if i < 0 {
			server.WriteError(w, http.StatusNotFound, "no Feature "+req.Feature)
			return
		}
		f := board.Features[i]
		started := false
		m.pilot.Exclusive(p.Path, func() {
			// Read again under the lock: Autopilot may have been turned on.
			if p, ok = m.reg.Get(req.Project); !ok {
				server.WriteError(w, http.StatusNotFound, "no such Project")
				return
			}
			branches := m.pilot.NoSessions(p.Path, f, m.sessionList())
			j := slices.IndexFunc(branches, func(b autopilot.NoSession) bool { return b.Ticket == req.Ticket })
			if j < 0 {
				writeHold(w, holdNoBranch, "#"+req.Ticket+" has no branch without a Session: a Session works on it, a PR is open, or it is merged")
				return
			}
			b := branches[j]
			if b.Agent {
				writeHold(w, holdAgentWorktree, "#"+req.Ticket+"'s branch is in an Agent worktree")
				return
			}
			if resumesItself(p, f, b, m.pilot.Resumed(p.Path, b), m.waitsForUser(p, board.Features)[f.ID]) {
				writeHold(w, holdAutopilotResumes, "Autopilot resumes #"+req.Ticket+"'s branch itself")
				return
			}
			id, err := m.sessions.startResume(p, projectAgent(p), autopilot.ResumeSkill(), b.Ref, b.Branch,
				tracker.Link{Feature: f.ID, Ticket: b.Ticket}, false)
			var held *heldError
			switch {
			case errors.Is(err, errUpdating):
				server.WriteError(w, http.StatusConflict, err.Error())
				return
			case errors.As(err, &held):
				// Git checked the branch out in an Agent worktree too.
				server.WriteErrorWith(w, http.StatusConflict, "#"+req.Ticket+"'s branch is checked out in "+held.worktree+", a Worktree fh didn't create",
					map[string]any{"reason": holdAgentWorktree, "worktree": held.worktree})
				return
			case err != nil:
				writeSessionError(w, err)
				return
			}
			server.WriteJSON(w, http.StatusAccepted, map[string]any{"session": id, "branch": b.Branch})
			started = true
		})
		if started {
			m.changed()
			stepAtOnce(m.reg, m.pilot, m.background, p.Path)
		}
	})
}
