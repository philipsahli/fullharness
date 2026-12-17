package app

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strings"

	"github.com/philipsahli/fullharness/internal/autopilot"
	"github.com/philipsahli/fullharness/internal/project"
	"github.com/philipsahli/fullharness/internal/server"
	"github.com/philipsahli/fullharness/internal/session"
	"github.com/philipsahli/fullharness/internal/tracker"
)

// registerStopPointRoutes adds what the user does at an Autopilot Stop
// point in the Inbox (#199, ADR-0014). Each action writes through the
// tracker write path (#192), records the action in the Autopilot history
// as the user's, and steps that Project at once instead of at the next
// tick.
func registerStopPointRoutes(srv *server.Server, reg *project.Registry, b *boards, sessions *session.Manager, pilot *autopilot.Runner, background func(func(context.Context))) {
	// Approve spec (#229): the Spec becomes ready-for-agent, so Autopilot's
	// next step on it starts.
	srv.Handle("POST /api/autopilot/approve", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Project string `json:"project"`
			Feature string `json:"feature"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.Project == "" || req.Feature == "" {
			server.WriteError(w, http.StatusBadRequest, `send {"project": "…", "feature": "…"}`)
			return
		}
		logAbout(w, req.Project)
		p, f, ok := specAtApproval(w, reg, b, sessions, req.Project, req.Feature)
		if !ok {
			return
		}
		next := tracker.FeatureStep(tracker.StageSpec)
		// The write runs to the end even if the tab goes away (#215): a
		// half-done Approve would leave the user guessing.
		err := tracker.MarkReady(context.WithoutCancel(r.Context()), p.Path, f.Ref)
		switch {
		case errors.Is(err, tracker.ErrBadRef) || errors.Is(err, tracker.ErrNoWrites):
			server.WriteError(w, http.StatusBadRequest, err.Error())
			return
		case err != nil:
			// gh (or the file write) failed: the message is its own.
			server.WriteError(w, http.StatusBadGateway, err.Error())
			return
		}
		b.expire(p.Path)
		reg.FetchPRs(p.Path)
		pilot.Answered(autopilot.Step{Project: p.Path, Feature: f.ID, Skill: next.Skill}, autopilot.AnswerApprove)
		w.WriteHeader(http.StatusNoContent)
		stepAtOnce(reg, pilot, background, p.Path)
	})

	// Reject (#225): the user's note goes to the Spec, and the Spec goes
	// back to Autopilot for a revision with that note; when the revision
	// ends, the Spec waits at Approve spec again.
	srv.Handle("POST /api/autopilot/reject", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Project string `json:"project"`
			Feature string `json:"feature"`
			Note    string `json:"note"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.Project == "" || req.Feature == "" {
			server.WriteError(w, http.StatusBadRequest, `send {"project": "…", "feature": "…", "note": "…"}`)
			return
		}
		logAbout(w, req.Project) // never the note: the user typed it
		note := strings.TrimSpace(req.Note)
		if note == "" {
			server.WriteError(w, http.StatusBadRequest, tracker.ErrEmptyNote.Error())
			return
		}
		p, f, ok := specAtApproval(w, reg, b, sessions, req.Project, req.Feature)
		if !ok {
			return
		}
		// As with Approve, the write runs to the end if the tab goes away.
		err := tracker.CommentSpec(context.WithoutCancel(r.Context()), p.Path, f.Ref, note)
		switch {
		case errors.Is(err, tracker.ErrBadRef) || errors.Is(err, tracker.ErrNoWrites):
			server.WriteError(w, http.StatusBadRequest, err.Error())
			return
		case err != nil:
			server.WriteError(w, http.StatusBadGateway, err.Error())
			return
		}
		b.expire(p.Path)
		pilot.Rejected(p.Path, f.ID, f.Ref, note)
		w.WriteHeader(http.StatusNoContent)
		stepAtOnce(reg, pilot, background, p.Path)
	})

	// Accept at Roadmap candidates (#702): the Feature moves to Now through
	// the Roadmap write, so Autopilot can start its work at once.
	srv.Handle("POST /api/autopilot/accept-candidate", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Project string `json:"project"`
			Feature string `json:"feature"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.Project == "" || req.Feature == "" {
			server.WriteError(w, http.StatusBadRequest, `send {"project": "…", "feature": "…"}`)
			return
		}
		logAbout(w, req.Project)
		p, ok := reg.Get(req.Project)
		if !ok {
			server.WriteError(w, http.StatusNotFound, "no such Project")
			return
		}
		board, ok := b.read(p.Path, false)
		if !ok {
			// As the Roadmap move answers: gh's error is 502, a Project with
			// no tracker, where no gh ran, 400.
			code := http.StatusBadRequest
			if board.Tracker == tracker.KindGitHub {
				code = http.StatusBadGateway
			}
			server.WriteError(w, code, board.Note)
			return
		}
		if !p.Autopilot {
			// No Stop point waits with Autopilot off, so nothing to accept.
			server.WriteError(w, http.StatusConflict, "Autopilot is off for this Project")
			return
		}
		// One read for the check and the move: the group the move leaves is
		// the one the check saw.
		tracker.Derive(board.Features, sessions.Links(p.Path))
		i := slices.IndexFunc(board.Features, func(f tracker.Feature) bool { return f.ID == req.Feature })
		if i < 0 {
			server.WriteError(w, http.StatusNotFound, "no such Feature")
			return
		}
		// Only a Feature of the list the Project waits at now: one the board
		// has moved on from, or that was never proposed, is not Accept's.
		if !slices.ContainsFunc(pilot.Candidates(p.Path, board.Features), func(c autopilot.Candidate) bool { return c.Feature == req.Feature }) {
			server.WriteError(w, http.StatusConflict, "this Feature is not a Roadmap candidate now")
			return
		}
		if !moveRoadmap(w, r, b, p.Path, board.Features[i], tracker.RoadmapNow) {
			return
		}
		pilot.AnsweredCandidates(p.Path, autopilot.AnswerAccept, []string{req.Feature})
		w.WriteHeader(http.StatusNoContent)
		stepAtOnce(reg, pilot, background, p.Path)
	})

	// Dismiss at Roadmap candidates (#702): {"project", "candidates"}, the
	// list the user saw. The decision keeps that list away until the board
	// makes another one; a list that changed meanwhile still shows.
	srv.Handle("POST /api/autopilot/dismiss-candidates", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Project    string   `json:"project"`
			Candidates []string `json:"candidates"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.Project == "" || len(req.Candidates) == 0 {
			server.WriteError(w, http.StatusBadRequest, `send {"project": "…", "candidates": ["…"]}`)
			return
		}
		logAbout(w, req.Project)
		p, ok := reg.Get(req.Project)
		if !ok {
			server.WriteError(w, http.StatusNotFound, "no such Project")
			return
		}
		pilot.AnsweredCandidates(p.Path, autopilot.AnswerDismiss, req.Candidates)
		w.WriteHeader(http.StatusNoContent)
	})
}

// specAtApproval is Feature feature of Project project when its Spec waits
// at Approve spec. Otherwise it writes the error and ok is false.
func specAtApproval(w http.ResponseWriter, reg *project.Registry, b *boards, sessions *session.Manager, projectPath, feature string) (p project.Project, f tracker.Feature, ok bool) {
	p, ok = reg.Get(projectPath)
	if !ok {
		server.WriteError(w, http.StatusNotFound, "no such Project")
		return p, f, false
	}
	board, ok := b.read(p.Path, false)
	if !ok {
		server.WriteError(w, http.StatusBadGateway, board.Note)
		return p, f, false
	}
	tracker.Derive(board.Features, sessions.Links(p.Path))
	i := slices.IndexFunc(board.Features, func(f tracker.Feature) bool { return f.ID == feature })
	switch {
	case i < 0:
		server.WriteError(w, http.StatusNotFound, "no such Feature")
		return p, f, false
	case tracker.FeatureStep(tracker.StageSpec) == nil || board.Features[i].Closed ||
		board.Features[i].Stage != tracker.StageSpec || board.Features[i].Approved:
		server.WriteError(w, http.StatusConflict, "this Spec doesn't wait at Approve spec")
		return p, f, false
	}
	return p, board.Features[i], true
}

// stepAtOnce steps the Project in the background, if Autopilot is on for
// it, instead of waiting for the next tick (ADR-0014).
func stepAtOnce(reg *project.Registry, pilot *autopilot.Runner, background func(func(context.Context)), path string) {
	for _, ap := range autopilotProjects(reg) {
		if ap.Path == path {
			background(func(context.Context) { pilot.Step(ap, true) })
		}
	}
}
