package app

import (
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"slices"
	"strings"

	"github.com/philipsahli/fullharness/internal/agent"
	"github.com/philipsahli/fullharness/internal/project"
	"github.com/philipsahli/fullharness/internal/server"
	"github.com/philipsahli/fullharness/internal/session"
	"github.com/philipsahli/fullharness/internal/state"
	"github.com/philipsahli/fullharness/internal/tracker"
	"github.com/philipsahli/fullharness/internal/worktree"
)

type sessionDeps struct {
	projects *project.Registry
	sessions *session.Manager
	state    *state.Store
	agents   []agent.Definition
	// specs lists a Project's Specs for a new Idea's record; ok is false
	// when its tracker can't be read.
	specs func(project string) (ids []string, ok bool)
	log   *slog.Logger
}

// agentInfo is an Agent as the New Session and Start dialogs list it.
type agentInfo struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Missing string `json:"missing,omitempty"` // why it can't start, with the install command
	// With ?skill=<name> (a board button, #13): the slash command that runs
	// the skill for this Agent, or why it can't, or that none of the Agent's
	// Sessions has reported its commands yet.
	Skill           string `json:"skill,omitempty"`
	NoSkill         string `json:"noSkill,omitempty"`
	CommandsUnknown bool   `json:"commandsUnknown,omitempty"`
}

// newSession is a New Session request: an existing Worktree, or a new one on
// Branch, which may be a new branch or one with no Worktree yet (#327).
type newSession struct {
	Project  string `json:"project"`
	Worktree string `json:"worktree"`
	Branch   string `json:"branch"`
	Agent    string `json:"agent"`
	Prompt   string `json:"prompt"`
	// AutoApprove starts the Agent in its auto mode instead of asking.
	AutoApprove bool `json:"autoApprove"`
	// Link ties a Session started from the board to its Feature and Ticket.
	Link *tracker.Link `json:"link"`
	// Idea names a new Idea (Grill new idea): the Session gets a new
	// Worktree on idea/<slug of the name>, so it takes no Worktree or branch.
	Idea string `json:"idea"`
	// autopilot: Autopilot starts it; a tab can't ask for that.
	autopilot bool
}

// badRequest is a New Session request fh refuses, with the reason.
type badRequest string

func (e badRequest) Error() string { return string(e) }

func registerSessionRoutes(srv *server.Server, d sessionDeps) {
	srv.Handle("GET /api/agents", func(w http.ResponseWriter, r *http.Request) {
		skill := r.URL.Query().Get("skill")
		out := []agentInfo{}
		for _, a := range d.agents {
			info := agentInfo{ID: a.ID, Name: a.Name, Missing: a.Missing()}
			if skill != "" {
				switch cmd, known, err := d.skillCommand(a, skill); {
				case err != nil:
					info.NoSkill = err.Error()
				case !known:
					info.CommandsUnknown = true
				default:
					info.Skill = cmd
				}
			}
			out = append(out, info)
		}
		server.WriteJSON(w, http.StatusOK, out)
	})

	srv.Handle("POST /api/sessions", func(w http.ResponseWriter, r *http.Request) {
		var req newSession
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			server.WriteError(w, http.StatusBadRequest, "send {project, worktree or branch, agent, prompt}")
			return
		}
		sum, err := d.start(req)
		if err != nil {
			writeSessionError(w, err)
			return
		}
		server.WriteJSON(w, http.StatusCreated, sum)
	})

	srv.Handle("GET /api/sessions/{id}", func(w http.ResponseWriter, r *http.Request) {
		det, err := d.sessions.Get(r.PathValue("id"))
		if err != nil {
			writeSessionError(w, err)
			return
		}
		server.WriteJSON(w, http.StatusOK, det)
	})

	// Show full diff: a tool card's or permission request's diffs without
	// the cut at diff.MaxChanged lines.
	srv.Handle("GET /api/sessions/{id}/diffs/{item}", func(w http.ResponseWriter, r *http.Request) {
		files, err := d.sessions.FullDiffs(r.PathValue("id"), r.PathValue("item"))
		if err != nil {
			writeSessionError(w, err)
			return
		}
		server.WriteJSON(w, http.StatusOK, files)
	})

	srv.Handle("POST /api/sessions/{id}/prompt", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Text string `json:"text"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.Text == "" {
			server.WriteError(w, http.StatusBadRequest, `send {"text": "…"}`)
			return
		}
		accepted(w, d.sessions.Prompt(r.PathValue("id"), req.Text))
	})

	// Link an Idea to the Spec its grilling produced, as the board suggests.
	srv.Handle("POST /api/sessions/{id}/link-spec", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Spec string `json:"spec"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.Spec == "" {
			server.WriteError(w, http.StatusBadRequest, `send {"spec": "<the Spec's id on the board>"}`)
			return
		}
		if err := d.sessions.LinkSpec(r.PathValue("id"), req.Spec); err != nil {
			writeSessionError(w, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})

	// The Queued message (#93), one of session.QueuedAction: "edit" returns
	// its text for the composer; the others answer 202 or 204.
	srv.Handle("POST /api/sessions/{id}/queued", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Action session.QueuedAction `json:"action"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeSessionError(w, session.ErrQueuedVerb)
			return
		}
		text, err := d.sessions.Queued(r.PathValue("id"), req.Action)
		switch {
		case err != nil:
			writeSessionError(w, err)
		case req.Action == session.QueuedEdit:
			server.WriteJSON(w, http.StatusOK, map[string]string{"text": text})
		case req.Action == session.QueuedSendNow:
			w.WriteHeader(http.StatusAccepted)
		default:
			w.WriteHeader(http.StatusNoContent)
		}
	})

	srv.Handle("POST /api/sessions/{id}/cancel", func(w http.ResponseWriter, r *http.Request) {
		accepted(w, d.sessions.Cancel(r.PathValue("id")))
	})

	// Mode and config options (the model, say) are set only to what the
	// Agent offers, as the Session summary lists them.
	srv.Handle("POST /api/sessions/{id}/mode", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Mode string `json:"mode"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.Mode == "" {
			server.WriteError(w, http.StatusBadRequest, `send {"mode": "…"}`)
			return
		}
		noContent(w, d.sessions.SetMode(r.PathValue("id"), req.Mode))
	})

	srv.Handle("POST /api/sessions/{id}/option", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Option string `json:"option"`
			Value  string `json:"value"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.Option == "" || req.Value == "" {
			server.WriteError(w, http.StatusBadRequest, `send {"option": "…", "value": "…"}`)
			return
		}
		noContent(w, d.sessions.SetOption(r.PathValue("id"), req.Option, req.Value))
	})

	srv.Handle("POST /api/sessions/{id}/reopen", func(w http.ResponseWriter, r *http.Request) {
		accepted(w, d.sessions.Reopen(r.PathValue("id")))
	})

	// Close needs {"confirm": true} for a live Session: it stops the Agent.
	srv.Handle("POST /api/sessions/{id}/close", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Confirm bool `json:"confirm"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req) // an empty body means no confirmation
		if err := d.sessions.Close(r.PathValue("id"), req.Confirm); err != nil {
			writeSessionError(w, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})

	// A tab says every 15 s that it's looking at a Session (its conversation
	// is open and the tab visible), and when it stops. Looking clears a
	// finished turn's wait; a turn that ends while someone looks never waits.
	srv.Handle("POST /api/sessions/{id}/viewing", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Tab     string `json:"tab"`
			Viewing bool   `json:"viewing"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.Tab == "" {
			server.WriteError(w, http.StatusBadRequest, `send {"tab": "…", "viewing": true | false}`)
			return
		}
		if err := d.sessions.Viewing(r.PathValue("id"), req.Tab, req.Viewing); err != nil {
			writeSessionError(w, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})

	// Answering from the Inbox and from a Session card is the same request.
	srv.Handle("POST /api/inbox/{id}/answer", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Choice string `json:"choice"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			server.WriteError(w, http.StatusBadRequest, `send {"choice": "allow" | "deny" | "always"}`)
			return
		}
		if err := d.sessions.Answer(r.PathValue("id"), req.Choice); err != nil {
			writeSessionError(w, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
}

func accepted(w http.ResponseWriter, err error) {
	if err != nil {
		writeSessionError(w, err)
		return
	}
	w.WriteHeader(http.StatusAccepted)
}

func noContent(w http.ResponseWriter, err error) {
	if err != nil {
		writeSessionError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// writeSessionError maps every Session error to its status in one place.
func writeSessionError(w http.ResponseWriter, err error) {
	var bad badRequest
	var refused *worktree.RefusedError
	switch {
	case errors.As(err, &bad), errors.As(err, &refused), errors.Is(err, session.ErrChoice),
		errors.Is(err, session.ErrNotOffered), errors.Is(err, session.ErrQueuedVerb):
		server.WriteError(w, http.StatusBadRequest, err.Error())
	case errors.Is(err, session.ErrNotFound), errors.Is(err, session.ErrNoRequest), errors.Is(err, session.ErrNoItem):
		server.WriteError(w, http.StatusNotFound, err.Error())
	case errors.Is(err, session.ErrNoQueued), errors.Is(err, session.ErrNoTurn), errors.Is(err, session.ErrNotRunning), errors.Is(err, session.ErrWorktreeUse),
		errors.Is(err, session.ErrAnswered), errors.Is(err, session.ErrConfirm), errors.Is(err, session.ErrNoReopen),
		errors.Is(err, session.ErrNotExited), errors.Is(err, session.ErrRemoving), errors.Is(err, session.ErrFolderGone),
		errors.Is(err, session.ErrNotIdea), errors.Is(err, session.ErrIdeaLinked):
		server.WriteError(w, http.StatusConflict, err.Error())
	default:
		server.WriteError(w, http.StatusInternalServerError, err.Error())
	}
}

// start checks a New Session request and starts the Session.
func (d sessionDeps) start(req newSession) (session.Summary, error) {
	p, ok := d.projects.Get(req.Project)
	if !ok {
		return session.Summary{}, badRequest("no Project at " + req.Project)
	}
	i := slices.IndexFunc(d.agents, func(a agent.Definition) bool { return a.ID == req.Agent })
	if i < 0 {
		return session.Summary{}, badRequest("no Agent " + req.Agent)
	}
	def := d.agents[i]
	if missing := def.Missing(); missing != "" {
		return session.Summary{}, badRequest(def.Name + " can't start: " + missing)
	}
	launch := session.Launch{Project: p.Path, Prompt: req.Prompt, AutoApprove: req.AutoApprove, Link: req.Link, Autopilot: req.autopilot}
	if name := strings.TrimSpace(req.Idea); name != "" {
		branch, ok := tracker.IdeaBranch(name)
		switch {
		case !ok:
			return session.Summary{}, badRequest("an Idea's name needs letters or digits")
		case req.Worktree != "" || req.Branch != "":
			return session.Summary{}, badRequest("an Idea gets its own Worktree on " + branch + "; leave out worktree and branch")
		case req.Link != nil:
			return session.Summary{}, badRequest("an Idea links to its Spec later, once it has one")
		case worktree.HasBranch(p.Path, branch):
			// Checking out an old Idea's branch would mix its grilling into
			// this one.
			return session.Summary{}, badRequest("branch " + branch + " already exists; give the Idea another name")
		}
		prompt, err := d.grillPrompt(def, req.Prompt)
		if err != nil {
			return session.Summary{}, err
		}
		req.Branch, launch.Prompt = branch, prompt
		launch.Idea.Name = name
		launch.Idea.KnownSpecs, launch.Idea.SpecsRead = d.specs(p.Path)
	}
	if (req.Worktree == "") == (req.Branch == "") {
		return session.Summary{}, badRequest("pick an existing Worktree or a branch, not both")
	}
	wtPath, branch := req.Worktree, req.Branch
	if branch != "" {
		path, err := d.createWorktree(p.Path, branch)
		if err != nil {
			return session.Summary{}, err
		}
		wtPath = path
	} else {
		j := slices.IndexFunc(p.Worktrees, func(w worktree.Worktree) bool { return w.Path == wtPath })
		if j < 0 {
			return session.Summary{}, badRequest(wtPath + " is not a Worktree of " + p.Name)
		}
		switch wt := p.Worktrees[j]; {
		case wt.Agent:
			return session.Summary{}, badRequest("fh never starts a Session in an Agent worktree")
		case wt.Missing:
			return session.Summary{}, badRequest("the Worktree's folder is gone")
		default:
			branch = wt.Branch
		}
	}
	if req.Link != nil && req.Link.Feature == "" {
		return session.Summary{}, badRequest("a link names the Feature, and the Ticket if any")
	}
	launch.Worktree, launch.Branch = wtPath, branch
	return d.sessions.Start(def, launch)
}

// grillSkill is the skill an Idea Session starts with (spec #1, story 74).
const grillSkill = "grill-with-docs"

// skillCommand resolves skill to the slash command that runs it for Agent
// a, as the board's buttons do. known is false when none of a's Sessions
// has reported its commands yet; cmd is then "/<skill>", fh's best guess.
// err says the skill isn't installed for a.
func (d sessionDeps) skillCommand(a agent.Definition, skill string) (cmd string, known bool, err error) {
	names, known := d.state.Commands(a.ID)
	if !known {
		return "/" + skill, false, nil
	}
	name, ok := findSkill(names, skill)
	if !ok {
		return "", true, badRequest("`/" + skill + "` isn't installed for " + a.Name)
	}
	return "/" + name, true, nil
}

// grillPrompt is an Idea Session's starting prompt: the grill skill's
// command, then the prompt sent with the request unless it already starts
// with the command (the board's dialog prefills it).
func (d sessionDeps) grillPrompt(a agent.Definition, prompt string) (string, error) {
	cmd, _, err := d.skillCommand(a, grillSkill)
	if err != nil {
		return "", err
	}
	if prompt == cmd || strings.HasPrefix(prompt, cmd+" ") {
		return prompt, nil
	}
	return strings.TrimSpace(cmd + " " + prompt), nil
}

// findSkill finds skill among an Agent's slash command names: by exact name,
// or as a plugin's "<plugin>:<skill>" (spec #1, skill resolution). It
// returns the command name.
func findSkill(names []string, skill string) (string, bool) {
	for _, n := range names {
		if n == skill || strings.HasSuffix(n, ":"+skill) {
			return n, true
		}
	}
	return "", false
}

// createWorktree records the new Worktree in state.json before git creates
// it, so it can never exist unrecorded and show up as an Agent worktree.
func (d sessionDeps) createWorktree(repo, branch string) (string, error) {
	path := worktree.NewPath(repo, branch)
	if err := d.state.AddWorktree(path); err != nil {
		return "", err
	}
	if _, err := worktree.Create(repo, branch); err != nil {
		if rmErr := d.state.RemoveWorktree(path); rmErr != nil {
			d.log.Info("forget failed worktree", "path", path, "err", rmErr)
		}
		return "", err
	}
	d.log.Info("worktree created", "path", path)
	d.projects.Refresh()
	return path, nil
}
