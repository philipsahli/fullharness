package app

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"slices"
	"strconv"
	"sync"

	"github.com/philipsahli/fullharness/internal/autopilot"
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

// conflictFix is one ask. session is empty while fh still sends the turn.
// ended: fh has seen the Session's work on it end. reread: fh has read
// the PR again since.
type conflictFix struct {
	session string
	ended   bool
	reread  bool
}

func newConflictFixes() *conflictFixes { return &conflictFixes{all: map[prFix]*conflictFix{}} }

// claim takes pr for a new ask and reports true, unless an earlier ask is
// still open. Checked and set under one lock, so two clicks at once send
// one turn.
func (c *conflictFixes) claim(pr prFix, sessions []session.Summary) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	if fix, ok := c.all[pr]; ok && fix.open(sessions) {
		return false
	}
	c.all[pr] = &conflictFix{}
	return true
}

// sent names the Session that got the turn of a claimed ask.
func (c *conflictFixes) sent(pr prFix, sessionID string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.all[pr] = &conflictFix{session: sessionID}
}

func (c *conflictFixes) drop(pr prFix) {
	c.mu.Lock()
	defer c.mu.Unlock()
	delete(c.all, pr)
}

// open reports whether an ask of pr is still open (conflictFix.open).
func (c *conflictFixes) open(pr prFix, sessions []session.Summary) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	fix, ok := c.all[pr]
	return ok && fix.open(sessions)
}

// open: the turn is still being sent, or its Session still works on it.
func (f *conflictFix) open(sessions []session.Summary) bool {
	if f.session == "" {
		return true
	}
	i := slices.IndexFunc(sessions, func(s session.Summary) bool { return s.ID == f.session })
	return i >= 0 && turnOpen(sessions[i])
}

// advance reports whether pr still counts as being fixed, and moves its
// ask on. ended is true the one time fh sees the Session's work over. The
// PR read fh has then is older than the Agent's push and may still say
// the PR conflicts, so the caller reads the PR again and says so with
// rereadDone; fixing stays true until then, and the ask is gone after.
func (c *conflictFixes) advance(pr prFix, sessions []session.Summary) (fixing, ended bool) {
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

// forget drops the ask of a PR that doesn't conflict now, once its
// Session's work is over. While the Agent works the ask stays: GitHub
// says UNKNOWN for a moment after each push, and the PR may read as
// conflicting again right after.
func (c *conflictFixes) forget(pr prFix, sessions []session.Summary) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if fix, ok := c.all[pr]; ok && !fix.open(sessions) {
		delete(c.all, pr)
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

// fixing reports whether the Agent works on Ask the Agent to fix for pr,
// which conflicts with main. The one time that work is seen over, fh
// reads the PRs again in the background and looks again.
func (m merger) fixing(repo string, pr tracker.PR, sessions []session.Summary) bool {
	key := prFix{Project: repo, Number: pr.Number}
	fixing, ended := m.fixes.advance(key, sessions)
	if ended {
		m.background(func(context.Context) {
			m.boards.read(repo, true) // a failed read keeps the old one: the item is back
			m.fixes.rereadDone(key)
			m.changed()
		})
	}
	return fixing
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

// projectAgent is the Agent fh starts in p by itself: the Project's, or
// Claude Code when it names none.
func projectAgent(p project.Project) string {
	if p.Agent == "" {
		return defaultAutopilotAgent
	}
	return p.Agent
}

// branchSessions are the Sessions in p's tree on branch: live is the one
// that takes a turn, "" when none does; exited are the Exited ones. auto
// is true when Autopilot started any of them.
func branchSessions(p project.Project, branch string, sessions []session.Summary) (live string, exited []string, auto bool) {
	for _, w := range p.Worktrees {
		if w.Branch != branch {
			continue
		}
		for _, s := range sessions {
			switch {
			case s.Worktree != w.Path:
				continue
			case s.State == session.Exited:
				exited = append(exited, s.ID)
			case live == "":
				live = s.ID
			}
			auto = auto || s.Autopilot
		}
	}
	return live, exited, auto
}

// holdAgentWorktree: the PR's branch is checked out in a Worktree fh
// didn't create, so Ask the Agent to fix starts nothing (#645).
const holdAgentWorktree = "agent-worktree"

// heldError: an Agent worktree holds the PR's branch.
type heldError struct{ worktree string }

func (e *heldError) Error() string {
	return "the PR's branch is checked out in " + e.worktree + ", a Worktree fh didn't create"
}

// agentWorktreeOn is the Agent worktree with branch checked out, or "".
func agentWorktreeOn(p project.Project, branch string) string {
	for _, w := range p.Worktrees {
		if w.Branch == branch && w.Agent && !w.Missing {
			return w.Path
		}
	}
	return ""
}

// askFix sends conflictPrompt to the Session on pr's branch, or starts one
// there (startOnBranch, ADR-0016). byAutopilot: Autopilot asks, so a new
// Session is its own. in is the Agent worktree the user picked for the new
// Session, or "" (#645).
func (m merger) askFix(p project.Project, pr tracker.PR, byAutopilot bool, in string) (id string, started bool, err error) {
	var link *tracker.Link
	if feature, t, ok, _ := m.ticketOf(p.Path, pr.Number); ok {
		link = &tracker.Link{Feature: feature, Ticket: t.Number}
	}
	by := userAsks
	if byAutopilot {
		by = autopilotAsks
	}
	return m.sessions.startOnBranch(p, pr.HeadRefName, conflictPrompt, link, by, in)
}

// asker says who runs a prompt on a branch through startOnBranch, and so
// whose a new Session is and which Exited Sessions it closes.
type asker int

const (
	// userAsks: Ask the Agent to fix. A new Session on a branch of
	// Autopilot's is Autopilot's too, so the branch stays Autopilot's and
	// its next steps find the Session.
	userAsks asker = iota
	// autopilotAsks: Autopilot's rebase turn or resume; the Session is
	// Autopilot's.
	autopilotAsks
	// userResumes: the Inbox's Resume (#564). The Session is the user's,
	// whoever worked on the branch before. Autopilot's Exited Sessions
	// there stay open: closing the one Autopilot waits on hands it the
	// Project back, which is the user's call, not a side effect of Resume.
	userResumes
)

// startOnBranch is the one path that runs prompt on branch, for Ask the
// Agent to fix (ADR-0016) and the resume of a Branch with no Session
// (ADR-0017). It sends prompt to the live Session in the Worktree on
// branch as a Queued message (#93). With only an Exited Session there, a
// new one starts in the same Worktree with the Project's Agent and that
// prompt, and fh then closes the Exited one, so the Worktree keeps one
// Session. With no Worktree on the branch, the new Session gets a new
// Worktree on it. started is true when a new Session started; link is
// its link, if any. by says whose a new Session is (asker). in is the
// Agent worktree the user picked, or "": fh starts no Session in an Agent
// worktree unasked (#645), Autopilot never asks.
func (d sessionDeps) startOnBranch(p project.Project, branch, prompt string, link *tracker.Link, by asker, in string) (id string, started bool, err error) {
	all := d.sessions.List()
	live, exited, auto := branchSessions(p, branch, all)
	switch by {
	case autopilotAsks:
		auto = true
	case userResumes:
		auto = false
		exited = slices.DeleteFunc(exited, func(id string) bool {
			return slices.ContainsFunc(all, func(s session.Summary) bool { return s.ID == id && s.Autopilot })
		})
	}
	if live != "" {
		switch err := d.sessions.Prompt(live, prompt); {
		case err == nil:
			return live, false, nil
		case !errors.Is(err, session.ErrNotRunning):
			return "", false, err
		}
		exited = append(exited, live) // it exited between the list and the prompt
	}
	if d.updating() {
		return "", false, errUpdating
	}
	// git checks a branch out in one Worktree only, and fh starts no
	// Session in one it didn't create unasked (#645): say which one holds it.
	held := agentWorktreeOn(p, branch)
	if held != "" && held != in {
		return "", false, &heldError{worktree: held}
	}
	// A new Session on a branch of Autopilot's is Autopilot's too, so the
	// branch stays Autopilot's and its next steps find the Session.
	req := starter.Request{Project: p.Path, Agent: projectAgent(p), Prompt: prompt, Autopilot: auto, Link: link}
	req.Worktree, req.Branch = d.worktreeFor(p.Path, branch)
	if held != "" {
		req.Worktree, req.Branch, req.InAgentWorktree = held, "", true
	}
	sum, err := d.start.Start(req)
	if err != nil {
		return "", false, err // the Exited Session stays, with its conversation
	}
	for _, old := range exited {
		if err := d.sessions.Close(old, false); err != nil {
			d.log.Warn("close the Exited Session on a branch failed", "session", old, "branch", branch, "err", err)
		}
	}
	return sum.ID, true, nil
}

// autopilotAsksFirst reports whether Autopilot sends the next rebase turn
// for pr, the PR of f's Ticket t, before the user gets the item: the PR
// is Autopilot's own, in a Feature in Now of a Project with Autopilot on,
// and Autopilot is about to send that turn (FixesConflictNext) (#296).
func (m merger) autopilotAsksFirst(p project.Project, f tracker.Feature, t tracker.Ticket, pr tracker.PR, sessions []session.Summary) bool {
	return p.Autopilot && f.Roadmap == tracker.RoadmapNow && m.ownPR(p.Path, f.ID, t.Number, pr, sessions) &&
		m.pilot.FixesConflictNext(p.Path, f.ID, t.Number, pr.Number)
}

// conflictOwn is autopilot.Deps.Conflict: how PR n of feature's Ticket
// ticket stands to main, read again from gh, if the PR is Autopilot's
// (ownPR) and no turn of Ask the Agent to fix runs for it. The ownership
// check reads the PRs and the board fh has, so a PR that is not
// Autopilot's costs no gh call.
func (m merger) conflictOwn(ctx context.Context, sessions []session.Summary, repo, feature, ticket string, n int) (autopilot.ConflictState, error) {
	known, ok := m.boards.prs(ctx, repo)
	if !ok {
		return autopilot.ConflictSkip, nil // gh can't be read now: the next look tries again
	}
	pr, ok := find(known, n)
	if !ok || !m.ownPR(repo, feature, ticket, pr, sessions) || m.fixes.open(prFix{Project: repo, Number: n}, sessions) {
		return autopilot.ConflictSkip, nil
	}
	prs, err := tracker.FetchPRs(ctx, repo)
	if err != nil {
		return autopilot.ConflictSkip, err
	}
	pr, ok = find(prs, n)
	switch {
	case !ok || pr.Record().State != tracker.PROpen:
		return autopilot.ConflictGone, nil
	case pr.Record().Merge == tracker.MergeDirty:
		return autopilot.ConflictStays, nil
	case pr.MergeStateStatus == "UNKNOWN": // GitHub works it out after a push
		return autopilot.ConflictSkip, nil
	}
	return autopilot.ConflictGone, nil
}

// fixOwn is autopilot.Deps.FixConflict: Autopilot's Ask the Agent to fix
// for PR n, which conflictOwn just read as its own and conflicting.
func (m merger) fixOwn(ctx context.Context, repo string, n int) (string, error) {
	p, ok := m.reg.Get(repo)
	if !ok {
		return "", errors.New("no such Project")
	}
	prs, _ := m.boards.prs(ctx, repo) // conflictOwn read them just now; unread, find fails below
	pr, ok := find(prs, n)
	if !ok {
		return "", errors.New("no PR #" + strconv.Itoa(n))
	}
	key := prFix{Project: p.Path, Number: n}
	if !m.fixes.claim(key, m.sessionList()) {
		return "", errors.New("the Agent is already fixing PR #" + strconv.Itoa(n))
	}
	id, _, err := m.askFix(p, pr, true, "")
	if err != nil {
		m.fixes.drop(key)
		return "", err
	}
	m.fixes.sent(key, id)
	m.changed()
	return id, nil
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
			// Worktree: the user picked the Agent worktree that holds the
			// PR's branch (#645).
			Worktree string `json:"worktree"`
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
		if !m.fixes.claim(key, m.sessionList()) {
			writeHold(w, holdFixing, "the Agent is already fixing PR #"+strconv.Itoa(pr.Number))
			return
		}
		// While no look runs: a look that found the Ticket at rest before
		// the turn began would otherwise record the Stop point again after
		// the user's answer, while the user's turn runs (#654).
		var id string
		var started bool
		m.pilot.Exclusive(p.Path, func() {
			if id, started, err = m.askFix(p, pr, false, req.Worktree); err != nil {
				return
			}
			// At Autopilot's Stop point the click is the user's answer.
			if feature, t, ok, _ := m.ticketOf(p.Path, pr.Number); ok {
				if stop, waits := m.pilot.ConflictStop(p.Path, feature, t.Number); waits {
					m.pilot.Answered(stop.Step, autopilot.AnswerAskFix)
				}
			}
		})
		if err != nil {
			m.fixes.drop(key)
		}
		var held *heldError
		switch {
		case errors.Is(err, errUpdating):
			server.WriteError(w, http.StatusConflict, err.Error())
			return
		case errors.As(err, &held):
			server.WriteErrorWith(w, http.StatusConflict, err.Error(), map[string]any{"reason": holdAgentWorktree, "worktree": held.worktree})
			return
		case err != nil:
			writeSessionError(w, err)
			return
		}
		m.fixes.sent(key, id)
		server.WriteJSON(w, http.StatusAccepted, map[string]any{"session": id, "started": started, "branch": pr.HeadRefName})
		m.changed()
		stepAtOnce(m.reg, m.pilot, m.background, p.Path)
	})
}
