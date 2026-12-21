package app

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"slices"

	"github.com/philipsahli/fullharness/internal/autopilot"
	"github.com/philipsahli/fullharness/internal/project"
	"github.com/philipsahli/fullharness/internal/server"
	"github.com/philipsahli/fullharness/internal/session"
	"github.com/philipsahli/fullharness/internal/tracker"
)

// specWriter closes and reopens Specs from the Feature page (#297,
// ADR-0016), and closes a Ticket whose PR is merged from its row (#442).
type specWriter struct {
	reg        *project.Registry
	boards     *boards
	sessions   *session.Manager
	pilot      *autopilot.Runner
	background func(func(context.Context))
	// changed: a closed or reopened Spec changes the Feature's Autopilot
	// status, which must not wait for Autopilot's next look (ADR-0013).
	changed func()
	// closed: fh closed the Spec of a Feature, so its Close Spec #N item
	// leaves the Inbox.
	closed func(project, feature string)
}

// feature is Feature id of Project path with its Stages derived. refresh
// reads the tracker past fh's cache, as a write does before it runs.
// Otherwise it writes the error and ok is false.
func (s specWriter) feature(w http.ResponseWriter, path, id string, refresh bool) (p project.Project, f tracker.Feature, ok bool) {
	p, ok = s.reg.Get(path)
	if !ok {
		server.WriteError(w, http.StatusNotFound, "no such Project")
		return p, f, false
	}
	board, ok := s.boards.read(p.Path, refresh)
	if !ok {
		server.WriteError(w, http.StatusBadGateway, board.Note)
		return p, f, false
	}
	tracker.Derive(board.Features, s.sessions.Links(p.Path))
	i := slices.IndexFunc(board.Features, func(f tracker.Feature) bool { return f.ID == id })
	if i < 0 {
		server.WriteError(w, http.StatusNotFound, "no such Feature")
		return p, f, false
	}
	return p, board.Features[i], true
}

// asked is the Feature a write's body names, {"project", "feature"}, read
// from the tracker again. Otherwise it writes the error and ok is false.
func (s specWriter) asked(w http.ResponseWriter, r *http.Request) (p project.Project, f tracker.Feature, ok bool) {
	var req struct {
		Project string `json:"project"`
		Feature string `json:"feature"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.Project == "" || req.Feature == "" {
		server.WriteError(w, http.StatusBadRequest, `send {"project": "…", "feature": "…"}`)
		return p, f, false
	}
	logAbout(w, req.Project)
	p, f, ok = s.feature(w, req.Project, req.Feature, true)
	if ok {
		logAbout(w, p.Path, slog.String("issue", f.Ref))
	}
	return p, f, ok
}

// closeComment is the comment fh closes f's Spec with; "" in local
// markdown, which has no comments, and when no PR of f was merged.
func closeComment(repo string, f tracker.Feature) string {
	if kind, _ := tracker.Detect(repo); kind != tracker.KindGitHub {
		return ""
	}
	return tracker.SpecCloseComment(mergedPRs(f))
}

// openTickets are f's Tickets that aren't closed.
func openTickets(f tracker.Feature) []tracker.Ticket {
	var open []tracker.Ticket
	for _, t := range f.Tickets {
		if !t.Closed {
			open = append(open, t)
		}
	}
	return open
}

// whyNotClosable says why fh won't close f's Spec; "" when it would: the Spec is
// open and every one of its Tickets is closed (ADR 0008).
func whyNotClosable(f tracker.Feature) string {
	switch open := openTickets(f); {
	case f.Closed:
		return "Spec " + f.Ref + " is closed already"
	case len(f.Tickets) == 0:
		return "Spec " + f.Ref + " has no Tickets yet"
	case len(open) > 0:
		return "Ticket #" + open[0].Number + " of Spec " + f.Ref + " is still open"
	}
	return ""
}

// mergedPRs are the merged PRs of f's Tickets, which the close comment
// names.
func mergedPRs(f tracker.Feature) []int {
	prs := []int{}
	for _, t := range f.Tickets {
		prs = append(prs, mergedOf(t)...)
	}
	return prs
}

// mergedOf are t's merged PRs, ascending; never nil.
func mergedOf(t tracker.Ticket) []int {
	prs := []int{}
	for _, pr := range t.PRs {
		if pr.State == tracker.PRMerged {
			prs = append(prs, pr.Number)
		}
	}
	slices.Sort(prs)
	return prs
}

// retroNext: once f's Spec is closed, the retro is Autopilot's next step for
// the Feature. The step fh takes at once starts it, unless Autopilot waits
// at a Stop point or runs another turn of the Project; then it starts when
// that is over. why says, for the dialog, why the retro isn't Autopilot's.
func retroNext(reg *project.Registry, pilot *autopilot.Runner, p project.Project, f tracker.Feature) (starts bool, why string) {
	on := slices.ContainsFunc(autopilotProjects(reg), func(ap autopilot.Project) bool { return ap.Path == p.Path })
	switch {
	case f.Roadmap != tracker.RoadmapNow:
		return false, f.Title + " isn't in Now, so Autopilot starts nothing."
	case !on:
		return false, "Autopilot is off for " + p.Name + ", so it starts nothing."
	case !pilot.StartsRetro(p.Path, f.ID):
		return false, "Autopilot runs the retro only of a Feature it worked on, and only once, so it starts nothing."
	}
	return true, ""
}

func registerSpecRoutes(srv *server.Server, s specWriter) {
	// What the Close Spec dialog shows for a Feature: its Tickets with
	// their merged PRs, the comment fh closes the Spec with, and whether
	// the retro is then Autopilot's next step. A Spec fh won't close answers 409.
	srv.Handle("GET /api/specs/close", func(w http.ResponseWriter, r *http.Request) {
		p, f, ok := s.feature(w, r.URL.Query().Get("project"), r.URL.Query().Get("feature"), false)
		if !ok {
			return
		}
		if why := whyNotClosable(f); why != "" {
			server.WriteError(w, http.StatusConflict, why)
			return
		}
		kind, _ := tracker.Detect(p.Path)
		retro, why := retroNext(s.reg, s.pilot, p, f)
		server.WriteJSON(w, http.StatusOK, map[string]any{"ref": f.Ref, "title": f.Title, "tracker": kind,
			"comment": closeComment(p.Path, f), "retro": retro, "noRetro": why})
	})

	// Close the Spec of {"project", "feature"}. fh reads the tracker again
	// first and refuses, without a write, unless every Ticket is closed.
	// Afterwards it steps the Project's Autopilot at once, so the retro of
	// a Feature in Now starts without waiting for the next tick; the answer
	// says in "retro" whether the retro is Autopilot's next step.
	srv.Handle("POST /api/specs/close", func(w http.ResponseWriter, r *http.Request) {
		p, f, ok := s.asked(w, r)
		if !ok {
			return
		}
		if why := whyNotClosable(f); why != "" {
			server.WriteError(w, http.StatusConflict, why)
			return
		}
		// The write runs to the end even if the tab goes away (#215).
		if !writeDone(w, tracker.CloseSpec(context.WithoutCancel(r.Context()), p.Path, f.Ref, mergedPRs(f))) {
			return
		}
		retro, _ := retroNext(s.reg, s.pilot, p, f)
		s.boards.expire(p.Path)
		s.closed(p.Path, f.ID)
		s.changed()
		server.WriteJSON(w, http.StatusOK, map[string]any{"comment": closeComment(p.Path, f), "retro": retro})
		stepAtOnce(s.reg, s.pilot, s.background, p.Path)
	})

	// Reopen the Spec of {"project", "feature"}, which was closed while a
	// Ticket is still open. fh reads the tracker again first and refuses
	// otherwise. The answer names the Stage the Feature reads at again: the
	// earliest among its open Tickets.
	srv.Handle("POST /api/specs/reopen", func(w http.ResponseWriter, r *http.Request) {
		p, f, ok := s.asked(w, r)
		if !ok {
			return
		}
		switch {
		case !f.Closed:
			server.WriteError(w, http.StatusConflict, "Spec "+f.Ref+" is open already")
			return
		case len(openTickets(f)) == 0:
			server.WriteError(w, http.StatusConflict, "Spec "+f.Ref+" has no open Ticket: fh reopens only a Spec closed while a Ticket is still open")
			return
		}
		if !writeDone(w, tracker.ReopenSpec(context.WithoutCancel(r.Context()), p.Path, f.Ref)) {
			return
		}
		s.boards.expire(p.Path)
		s.changed()
		// Stage is derived, never stored: this is what the board reads next.
		reopened := []tracker.Feature{f}
		reopened[0].Closed = false
		tracker.Derive(reopened, s.sessions.Links(p.Path))
		server.WriteJSON(w, http.StatusOK, map[string]any{"stage": reopened[0].Stage})
	})
}

// writeDone reports whether a tracker write worked. Otherwise it writes the
// error: 400 for a write this tracker doesn't have, else gh's own message
// (or the file write's) unchanged.
func writeDone(w http.ResponseWriter, err error) bool {
	switch {
	case err == nil:
		return true
	case errors.Is(err, tracker.ErrBadRef) || errors.Is(err, tracker.ErrNoWrites) || errors.Is(err, tracker.ErrNoLocalReopen):
		server.WriteError(w, http.StatusBadRequest, err.Error())
	default:
		server.WriteError(w, http.StatusBadGateway, ghMessage(err))
	}
	return false
}
