package app

import (
	"net/http"
	"path/filepath"
	"sync"

	"github.com/philipsahli/fullharness/internal/autopilot/status"
	"github.com/philipsahli/fullharness/internal/project"
	"github.com/philipsahli/fullharness/internal/server"
	"github.com/philipsahli/fullharness/internal/session"
	"github.com/philipsahli/fullharness/internal/tracker"
)

// Running is what a quit of fh would stop right now: the one answer to
// "what is running" (#386). The Quit warning lists it, and so does the
// update button (#391), because an update restarts fh. "Update when nothing
// runs" waits on less than this list: see holdsUpdate.
type Running struct {
	Sessions  []RunningSession `json:"sessions"`
	Autopilot []RunningTurn    `json:"autopilot"`
}

// RunningSession is a Session that is Starting, Working or Waiting. Idle
// and Exited Sessions lose nothing at a quit: fh shows them again at the
// next start and the Agent keeps its history.
type RunningSession struct {
	ID          string `json:"id"`
	Title       string `json:"title"`
	Project     string `json:"project"`
	ProjectName string `json:"projectName"`
	State       string `json:"state"`
}

// RunningTurn is a Feature whose Autopilot turn runs: its Autopilot status
// is running. The turn's Session is in Sessions too; this entry says which
// Feature stops moving.
type RunningTurn struct {
	Project     string `json:"project"`
	ProjectName string `json:"projectName"`
	Feature     string `json:"feature"`
	// Title is the Feature's title as of the last board read; empty when no
	// read has listed the Feature.
	Title  string `json:"title,omitempty"`
	Skill  string `json:"skill,omitempty"`
	Ticket string `json:"ticket,omitempty"`
}

// Any reports whether anything runs.
func (r Running) Any() bool { return len(r.Sessions) > 0 || len(r.Autopilot) > 0 }

// runningNow reads what runs from what fh already holds in memory, so it is
// safe to call from the app's quit hook: no git or gh call.
func runningNow(reg *project.Registry, sessions *session.Manager, statuses *autopilotStatuses, titles *featureTitles) Running {
	names := map[string]string{}
	for _, p := range reg.List() {
		names[p.Path] = p.Name
	}
	name := func(path string) string {
		if n := names[path]; n != "" {
			return n
		}
		return filepath.Base(path) // the Project was removed while its Session runs on
	}
	out := Running{Sessions: []RunningSession{}, Autopilot: []RunningTurn{}}
	for _, s := range sessions.List() {
		switch s.State {
		case session.Starting, session.Working, session.Waiting:
			out.Sessions = append(out.Sessions, RunningSession{ID: s.ID, Title: s.Title, Project: s.Project, ProjectName: name(s.Project), State: s.State})
		}
	}
	for _, st := range statuses.List() {
		if st.Kind == status.Running {
			out.Autopilot = append(out.Autopilot, RunningTurn{Project: st.Project, ProjectName: name(st.Project), Feature: st.Feature, Title: titles.of(st.Project, st.Feature), Skill: st.Skill, Ticket: st.Ticket})
		}
	}
	return out
}

// holdsUpdate reports whether "Update when nothing runs" still waits
// (upgrade.go): a Session is Starting or Working, or Waiting on an open
// permission request, or a Feature's Autopilot status is running. A Session
// that is Waiting only because nobody has read its finished turn holds
// nothing back: the update cuts no work there. Running still lists that
// Session, so the dialog and the Quit warning show it.
func holdsUpdate(sessions *session.Manager, statuses *autopilotStatuses) bool {
	for _, s := range sessions.List() {
		switch {
		case s.State == session.Starting, s.State == session.Working,
			s.State == session.Waiting && s.Waiting != session.WaitingTurn:
			return true
		}
	}
	for _, st := range statuses.List() {
		if st.Kind == status.Running {
			return true
		}
	}
	return false
}

// featureTitles keeps each Feature's title from the board reads the
// Autopilot statuses make anyway, so that naming a running Feature costs no
// board read of its own: a GitHub board is a gh call.
type featureTitles struct {
	mu     sync.Mutex
	titles map[string]string // by Project path and Feature ID
}

func (t *featureTitles) set(project string, features []tracker.Feature) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.titles == nil {
		t.titles = map[string]string{}
	}
	for _, f := range features {
		t.titles[project+"\n"+f.ID] = f.Title
	}
}

func (t *featureTitles) of(project, feature string) string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.titles[project+"\n"+feature]
}

// registerRunningRoute serves the list to the UI's dialogs.
func registerRunningRoute(srv *server.Server, running func() Running) {
	srv.Handle("GET /api/running", func(w http.ResponseWriter, r *http.Request) {
		server.WriteJSON(w, http.StatusOK, running())
	})
}
