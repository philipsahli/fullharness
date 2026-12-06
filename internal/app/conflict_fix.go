package app

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strconv"
	"sync"

	"github.com/philipsahli/fullharness/internal/project"
	"github.com/philipsahli/fullharness/internal/server"
	"github.com/philipsahli/fullharness/internal/session"
	"github.com/philipsahli/fullharness/internal/starter"
	"github.com/philipsahli/fullharness/internal/tracker"
)

// conflictPrompt is the turn Ask the Agent to fix sends (ADR-0016).
const conflictPrompt = "Rebase onto main and resolve the conflicts"

// prFix names a PR whose conflicts the Agent is fixing, as the UI gets it:
// the PR's Ticket row says so, and its Inbox item is gone.
type prFix struct {
	Project string `json:"project"`
	Number  int    `json:"number"`
}

// conflictFixes remembers, for each PR the user asked the Agent to fix,
// the Session that got the turn. fh keeps it in memory only: after a
// restart no Session runs, so no fix runs either.
type conflictFixes struct {
	mu  sync.Mutex
	all map[prFix]*conflictFix
}

// conflictFix is the Session that got the turn, whether fh has seen its
// work on it end, and whether fh has read the PR again since.
type conflictFix struct {
	session string
	ended   bool
	reread  bool
}

func newConflictFixes() *conflictFixes { return &conflictFixes{all: map[prFix]*conflictFix{}} }

func (c *conflictFixes) asked(pr prFix, sessionID string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.all[pr] = &conflictFix{session: sessionID}
}

func (c *conflictFixes) drop(pr prFix) {
	c.mu.Lock()
	defer c.mu.Unlock()
	delete(c.all, pr)
}

// open reports whether the Session that got pr's fix still works on it.
func (c *conflictFixes) open(pr prFix, sessions []session.Summary) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	fix, ok := c.all[pr]
	return ok && fix.open(sessions)
}

func (f *conflictFix) open(sessions []session.Summary) bool {
	i := slices.IndexFunc(sessions, func(s session.Summary) bool { return s.ID == f.session })
	return i >= 0 && turnOpen(sessions[i])
}

// running reports whether pr still counts as being fixed. ended is true
// the one time fh sees the Session's work on it over. The PR read fh has
// then is older than the Agent's push and may still say the PR conflicts,
// so the caller reads the PR again and says so with rereadDone; running
// stays true until then.
func (c *conflictFixes) running(pr prFix, sessions []session.Summary) (running, ended bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	fix, ok := c.all[pr]
	switch {
	case !ok:
		return false, false
	case fix.open(sessions):
		return true, false
	case fix.reread:
		delete(c.all, pr)
		return false, false
	case fix.ended:
		return true, false
	}
	fix.ended = true
	return true, true
}

// rereadDone: fh read pr again after its fix ended.
func (c *conflictFixes) rereadDone(pr prFix) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if fix, ok := c.all[pr]; ok && fix.ended {
		fix.reread = true
	}
}

// turnOpen: s runs a turn, or will run one without the user: it starts,
// works, waits on a permission request, or holds a Queued message.
func turnOpen(s session.Summary) bool {
	switch s.State {
	case session.Exited:
		return false
	case session.Starting, session.Working:
		return true
	case session.Waiting:
		return s.Waiting != session.WaitingTurn || s.Queued != ""
	}
	return s.Queued != ""
}

// holdFix says why fh won't ask the Agent to fix pr; reason is "" when it
// would: the PR is Open, not a Draft, and conflicts with main.
func holdFix(pr tracker.PR) (reason, msg string) {
	switch reason, msg = holdPR(pr); reason {
	case holdDirty:
		return "", ""
	case holdState:
		return reason, msg
	}
	return holdNoConflict, "PR #" + strconv.Itoa(pr.Number) + " doesn't conflict with main"
}

// askFix sends conflictPrompt to the Session in the Worktree on pr's
// branch as a Queued message (#93). An Exited Session there is closed and
// a new one starts in the same Worktree with the Project's Agent and that
// prompt, so the Worktree keeps one Session. With no Worktree on the
// branch, the new Session gets a new Worktree on it (ADR-0016). started
// is true when a new Session started.
func (m merger) askFix(p project.Project, pr tracker.PR) (id string, started bool, err error) {
	d := m.sessions
	all := d.sessions.List()
	auto := false
	for _, w := range p.Worktrees {
		if w.Branch != pr.HeadRefName || w.Main {
			continue
		}
		for _, s := range all {
			if s.Worktree != w.Path {
				continue
			}
			auto = auto || s.Autopilot
			if s.State != session.Exited {
				switch err := d.sessions.Prompt(s.ID, conflictPrompt); {
				case err == nil:
					return s.ID, false, nil
				case !errors.Is(err, session.ErrNotRunning):
					return "", false, err
				}
				// It exited between the list and the prompt.
			}
			if err := d.sessions.Close(s.ID, false); err != nil {
				return "", false, err
			}
		}
	}
	if d.updating() {
		return "", false, errUpdating
	}
	agent := p.Agent
	if agent == "" {
		agent = defaultAutopilotAgent
	}
	// A new Session for Autopilot's PR is Autopilot's too, so the PR stays
	// Autopilot's and its next steps find the Session.
	req := starter.Request{Project: p.Path, Agent: agent, Prompt: conflictPrompt, Autopilot: auto}
	if feature, t, ok, _ := m.ticketOf(p.Path, pr.Number); ok {
		req.Link = &tracker.Link{Feature: feature, Ticket: t.Number}
	}
	req.Worktree, req.Branch = d.worktreeFor(p.Path, pr.HeadRefName)
	sum, err := d.start.Start(req)
	return sum.ID, true, err
}

// registerFixRoute adds Ask the Agent to fix for PR number, which
// conflicts with main (#295, ADR-0016): one click, no dialog. fh reads the
// PR again first and refuses unless it is still Open, not a Draft and in
// conflict, and while the Agent works on an earlier ask. The answer names
// the Session that got the turn and says whether fh started it. fh then
// steps the Project's Autopilot at once.
func registerFixRoute(srv *server.Server, m merger) {
	srv.Handle("POST /api/prs/fix-conflicts", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Project string `json:"project"`
			Number  int    `json:"number"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.Project == "" || req.Number == 0 {
			server.WriteError(w, http.StatusBadRequest, `send {"project": "…", "number": <PR number>}`)
			return
		}
		p, ok := m.reg.Get(req.Project)
		if !ok {
			server.WriteError(w, http.StatusNotFound, "no such Project")
			return
		}
		// The read runs to the end even if the tab goes away (#215).
		prs, err := tracker.FetchPRs(context.WithoutCancel(r.Context()), p.Path)
		if err != nil {
			server.WriteError(w, http.StatusBadGateway, err.Error())
			return
		}
		pr, ok := find(prs, req.Number)
		if !ok {
			server.WriteError(w, http.StatusNotFound, "no PR #"+strconv.Itoa(req.Number))
			return
		}
		if reason, msg := holdFix(pr); reason != "" {
			writeHold(w, reason, msg)
			return
		}
		key := prFix{Project: p.Path, Number: pr.Number}
		if m.fixes.open(key, m.sessions.sessions.List()) {
			writeHold(w, holdFixing, "the Agent is already fixing PR #"+strconv.Itoa(pr.Number))
			return
		}
		id, started, err := m.askFix(p, pr)
		switch {
		case errors.Is(err, errUpdating):
			server.WriteError(w, http.StatusConflict, err.Error())
			return
		case err != nil:
			writeSessionError(w, err)
			return
		}
		m.fixes.asked(key, id)
		server.WriteJSON(w, http.StatusAccepted, map[string]any{"session": id, "started": started, "branch": pr.HeadRefName})
		m.changed()
		stepAtOnce(m.reg, m.pilot, m.background, p.Path)
	})
}
