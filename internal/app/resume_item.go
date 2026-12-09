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
const holdNoBranch = "no-branch"

// registerResumeRoute adds Resume, the button of the "#N has a branch but
// no Session" Inbox item (#564, ADR-0017). It reads the board and the
// Sessions again and refuses unless the Ticket still has a Branch with no
// Session outside an Agent worktree; so a second Resume while the first
// one's Session lives is refused. It starts through startResume, the start
// Autopilot's resume uses, with the Project's Agent. fh then steps the
// Project's Autopilot at once.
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
		tracker.Derive(board.Features, m.sessions.sessions.Links(p.Path))
		i := slices.IndexFunc(board.Features, func(f tracker.Feature) bool { return f.ID == req.Feature })
		if i < 0 {
			server.WriteError(w, http.StatusNotFound, "no Feature "+req.Feature)
			return
		}
		f := board.Features[i]
		// One Resume at a time, so two clicks can't both pass the check
		// before either Session is there.
		m.resuming.Lock()
		defer m.resuming.Unlock()
		branches := m.pilot.NoSessions(p.Path, f, m.sessions.sessions.List())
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
		id, err := m.sessions.startResume(p, projectAgent(p), autopilot.ResumeSkill(), b.Ref, b.Branch,
			tracker.Link{Feature: f.ID, Ticket: b.Ticket}, false)
		switch {
		case errors.Is(err, errUpdating):
			server.WriteError(w, http.StatusConflict, err.Error())
			return
		case err != nil:
			writeSessionError(w, err)
			return
		}
		server.WriteJSON(w, http.StatusAccepted, map[string]any{"session": id, "branch": b.Branch})
		m.changed()
		stepAtOnce(m.reg, m.pilot, m.background, p.Path)
	})
}
