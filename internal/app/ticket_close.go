package app

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"slices"

	"github.com/philipsahli/fullharness/internal/server"
	"github.com/philipsahli/fullharness/internal/tracker"
)

// whyTicketNotClosable says why fh won't close Ticket t from its row; ""
// when it would: t is open, a PR of it is merged and none is Open or Draft
// (#442). Such a Ticket is not Startable, so only the user moves it on.
func whyTicketNotClosable(t tracker.Ticket) string {
	switch {
	case t.Closed:
		return "Ticket #" + t.Number + " is closed already"
	case t.UnmergedPR:
		return "Ticket #" + t.Number + " has a PR that is not merged yet"
	case len(mergedOf(t)) == 0:
		return "Ticket #" + t.Number + " has no merged PR"
	}
	return ""
}

// registerTicketRoutes adds Close Ticket, the Ticket row's write for an
// open Ticket whose PR is merged (#442, ADR 0008).
func registerTicketRoutes(srv *server.Server, s specWriter) {
	// Close Ticket {"project", "feature", "ticket"}. fh reads the tracker
	// again first and refuses, without a write, unless the Ticket is open
	// with a merged PR and no unmerged one. The close names the newest
	// merged PR, as Also close in the Merge dialog does.
	srv.Handle("POST /api/tickets/close", func(w http.ResponseWriter, r *http.Request) {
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
		p, f, ok := s.feature(w, req.Project, req.Feature, true)
		if !ok {
			return
		}
		i := slices.IndexFunc(f.Tickets, func(t tracker.Ticket) bool { return t.Number == req.Ticket })
		if i < 0 {
			server.WriteError(w, http.StatusNotFound, "no such Ticket")
			return
		}
		t := f.Tickets[i]
		logAbout(w, p.Path, slog.String("issue", t.Ref))
		if why := whyTicketNotClosable(t); why != "" {
			server.WriteError(w, http.StatusConflict, why)
			return
		}
		merged := mergedOf(t)
		pr := merged[len(merged)-1]
		logAbout(w, p.Path, slog.Int("pr", pr), slog.String("issue", t.Ref))
		// The write runs to the end even if the tab goes away (#215).
		if !writeDone(w, tracker.CloseTicket(context.WithoutCancel(r.Context()), p.Path, t.Ref, pr)) {
			return
		}
		s.boards.expire(p.Path)
		s.changed()
		w.WriteHeader(http.StatusNoContent)
		// The close can unblock a Ticket, which Autopilot starts now.
		stepAtOnce(s.reg, s.pilot, s.background, p.Path)
	})
}
