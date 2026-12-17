package app

import (
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"slices"
	"time"

	"github.com/philipsahli/fullharness/internal/project"
	"github.com/philipsahli/fullharness/internal/server"
	"github.com/philipsahli/fullharness/internal/session"
	"github.com/philipsahli/fullharness/internal/worktree"
)

type worktreeDeps struct {
	projects *project.Registry
	sessions *session.Manager
	remover  worktreeRemover
	log      *slog.Logger
	// fetch is false with Options.NoFetch: the request then checks merged
	// against the refs it has.
	fetch bool
}

// removeFetchFresh is how old a good fetch of the Project may be for the
// remove request to use it instead of fetching again: long enough to cover
// the time from the dialog to the click, short enough that a merge on
// GitHub before the dialog opened is in it. A branch merged then stays
// merged, unless origin/main is force-pushed in those seconds.
const removeFetchFresh = 30 * time.Second

// registerWorktreeRoutes adds Remove Worktree. fh only removes a Worktree
// when the user asks and confirms; nothing calls this on its own (#1,
// stories 20 and 21). One confirm also closes the linked Sessions the
// confirmation named, when none is Starting or Working (#566).
func registerWorktreeRoutes(srv *server.Server, d worktreeDeps) {
	srv.Handle("POST /api/worktrees/remove", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Project string `json:"project"`
			Path    string `json:"path"`
			Confirm bool   `json:"confirm"`
			// Sessions are the IDs of the linked Sessions the confirmation
			// named, which the removal closes.
			Sessions []string `json:"sessions"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.Project == "" || req.Path == "" {
			server.WriteError(w, http.StatusBadRequest, `send {"project": "…", "path": "…", "confirm": true, "sessions": ["…"]}`)
			return
		}
		logAbout(w, req.Project)
		wt, status, reason := d.find(req.Project, req.Path)
		if reason != "" {
			server.WriteError(w, status, reason)
			return
		}
		if wt.Main || wt.Agent {
			server.WriteError(w, http.StatusBadRequest, wt.Removal)
			return
		}
		if req.Confirm {
			// From here until the removal is done no Session can start in
			// the Worktree, and the ones linked to it are those the user
			// confirmed to close.
			release, err := d.sessions.ReserveRemoval(req.Path, req.Sessions)
			var busy session.BusyError
			switch {
			case errors.As(err, &busy), errors.Is(err, session.ErrRemoving):
				server.WriteError(w, http.StatusConflict, err.Error())
				return
			case errors.Is(err, session.ErrLinked):
				// A Session started or went since the confirmation: ask
				// again, naming the Sessions as they are now.
				req.Confirm = false
			case err != nil:
				server.WriteError(w, http.StatusInternalServerError, err.Error())
				return
			default:
				defer release()
			}
		}
		// The branch may have been merged on GitHub since the last fetch,
		// and the last refresh may be 10 s old: decide on what git says now.
		// A failed fetch leaves the refs fh has; the answer carries git's
		// message. The dialog's request fetches, because its sentence says
		// whether the branch is merged; its confirm, seconds later, uses
		// that fetch.
		extra := map[string]any{}
		if d.fetch {
			if msg := d.projects.FetchNow(req.Project, removeFetchFresh); msg != "" {
				extra["fetchError"] = msg
			}
		}
		d.projects.Refresh()
		if wt, status, reason = d.find(req.Project, req.Path); reason != "" {
			server.WriteErrorWith(w, status, reason, extra)
			return
		}
		// After the fetch, only a reason this request settles may be left:
		// a linked Session, which it closes. A branch still not merged
		// refuses, though the list offered Remove to check it again.
		if wt.Removal != "" && (!wt.Recheck || !wt.IsMerged()) {
			server.WriteErrorWith(w, http.StatusConflict, wt.Removal, extra)
			return
		}
		if !req.Confirm {
			// The merge as just read, for the confirmation's sentence: the
			// tab's may be from before the fetch.
			extra["merge"], extra["base"] = wt.Merge, wt.Base
			d.askToConfirm(w, req.Path, extra)
			return
		}
		// A Session prompted during the fetch is Working now: it refuses,
		// and nothing is closed.
		if err := d.remover.remove(req.Project, req.Path, req.Sessions, nil); err != nil {
			server.WriteError(w, http.StatusConflict, err.Error())
			return
		}
		d.log.Info("worktree removed", "project", req.Project, "path", req.Path, "sessionsClosed", len(req.Sessions))
		d.projects.Refresh()
		w.WriteHeader(http.StatusNoContent)
	})
}

// find looks up the Worktree at path in project, or says why it can't.
func (d worktreeDeps) find(projectPath, path string) (worktree.Worktree, int, string) {
	p, ok := d.projects.Get(projectPath)
	if !ok {
		return worktree.Worktree{}, http.StatusNotFound, "no Project at " + projectPath
	}
	i := slices.IndexFunc(p.Worktrees, func(wt worktree.Worktree) bool { return wt.Path == path })
	if i < 0 {
		return worktree.Worktree{}, http.StatusBadRequest, path + " is not a Worktree of " + p.Name
	}
	return p.Worktrees[i], 0, ""
}

// linkedSession is a Session the confirmation names: removing the
// Worktree closes it.
type linkedSession struct {
	ID    string `json:"id"`
	Title string `json:"title"`
	State string `json:"state"`
}

// linkedSessions lists the Sessions in the Worktree at path, for a
// confirmation to name; [] rather than null when there is none.
func linkedSessions(m *session.Manager, path string) []linkedSession {
	list := []linkedSession{}
	for _, s := range m.LinkedTo(path) {
		list = append(list, linkedSession{ID: s.ID, Title: s.Title, State: s.State})
	}
	return list
}

// askToConfirm answers an unconfirmed removal with what it would delete
// that git doesn't track, and the Sessions it would close. `git worktree
// remove` takes ignored files such as .env or node_modules with the
// folder, and the confirmation names them. extra goes into the answer too.
func (d worktreeDeps) askToConfirm(w http.ResponseWriter, path string, extra map[string]any) {
	ignored, err := worktree.Ignored(path)
	if err != nil {
		server.WriteError(w, http.StatusInternalServerError, err.Error())
		return
	}
	extra["confirm"] = true
	extra["ignored"] = append([]string{}, ignored...) // [] rather than null
	extra["sessions"] = linkedSessions(d.sessions, path)
	server.WriteErrorWith(w, http.StatusConflict, "confirm to remove the Worktree", extra)
}
