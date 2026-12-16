package app

import (
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"slices"
	"strconv"

	"github.com/philipsahli/fullharness/internal/project"
	"github.com/philipsahli/fullharness/internal/scopecheck"
	"github.com/philipsahli/fullharness/internal/server"
	"github.com/philipsahli/fullharness/internal/session"
	"github.com/philipsahli/fullharness/internal/starter"
	"github.com/philipsahli/fullharness/internal/state"
	"github.com/philipsahli/fullharness/internal/tracker"
	"github.com/philipsahli/fullharness/internal/worktree"
)

type sessionDeps struct {
	projects *project.Registry
	sessions *session.Manager
	state    *state.Store
	// start starts Sessions for the route and for Autopilot.
	start *starter.Starter
	// updating reports whether brew runs for an update (upgrade.go): fh
	// then takes no new Session and no new message, and Autopilot starts
	// no turn, because the restart would cut them.
	updating func() bool
	// purposes derives a Purpose from the first message the user sends a
	// Session through these routes; Autopilot's prompts don't come here.
	purposes *purposes
	// scopes checks a message typed into the composer before it goes out
	// (scope.go); like purposes, only these routes use it.
	scopes *scopes
	// boards reads a Project's board for Attach, which takes only a Feature
	// the board has.
	boards *boards
	log    *slog.Logger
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
// Branch, which may be a new branch or one with no Worktree yet (#327). It
// has starter.Request's fields, so it converts to one.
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
	// Autopilot starts it; a tab can't ask for that.
	Autopilot bool `json:"-"`
	// Only Ask the Agent to fix starts a Session in an Agent worktree (#645).
	InAgentWorktree bool `json:"-"`
	// Notice is fh's own, for Start as new Session (#577); a tab can't send one.
	Notice string `json:"-"`
}

func registerSessionRoutes(srv *server.Server, d sessionDeps) {
	srv.Handle("GET /api/agents", func(w http.ResponseWriter, r *http.Request) {
		skill := r.URL.Query().Get("skill")
		out := []agentInfo{}
		for _, a := range d.start.Agents {
			info := agentInfo{ID: a.ID, Name: a.Name, Missing: a.Missing()}
			if skill != "" {
				switch cmd, known, err := d.start.SkillCommand(a, skill); {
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
		logAbout(w, req.Project)
		if d.updating() {
			server.WriteError(w, http.StatusConflict, errUpdating.Error())
			return
		}
		sum, err := d.start.Start(starter.Request(req))
		if err != nil {
			writeSessionError(w, err)
			return
		}
		// The new Session's own lines carry session=: so does its start.
		server.LogAttrs(w, slog.String("session", sum.ID))
		d.purposes.sent(sum, req.Prompt)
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
		if d.updating() {
			server.WriteError(w, http.StatusConflict, errUpdating.Error())
			return
		}
		id := r.PathValue("id")
		refused, err := d.scopes.send(r.Context(), id, req.Text)
		switch {
		case err != nil:
			writeSessionError(w, err)
		case refused != nil:
			// Not sent: the Session holds it as its refused message.
			server.WriteJSON(w, http.StatusOK, map[string]any{"refused": refused})
		default:
			d.purposes.sentTo(id, req.Text)
			w.WriteHeader(http.StatusAccepted)
		}
	})

	// A button on the refused message (#574), one of scopecheck.Button:
	// "dismiss" returns its text for the composer; "start-new-session"
	// answers 201 with the new Session, like POST /api/sessions;
	// "do-it-here" answers 202. "withContext" on "start-new-session" runs the
	// old Session's note turn first and answers once it has ended (#577).
	srv.Handle("POST /api/sessions/{id}/refused", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			ID          string            `json:"id"`
			Action      scopecheck.Button `json:"action"`
			WithContext bool              `json:"withContext"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeSessionError(w, errRefusedAction)
			return
		}
		if req.Action != scopecheck.Dismiss && d.updating() {
			server.WriteError(w, http.StatusConflict, errUpdating.Error())
			return
		}
		text, started, err := d.scopes.act(r.PathValue("id"), req.ID, req.Action, req.WithContext)
		switch {
		case err != nil:
			writeSessionError(w, err)
		case started != nil:
			d.purposes.sent(*started, text)
			server.WriteJSON(w, http.StatusCreated, started)
		case req.Action == scopecheck.Dismiss:
			server.WriteJSON(w, http.StatusOK, map[string]string{"text": text})
		default:
			w.WriteHeader(http.StatusAccepted)
		}
	})

	// The user's edit of the Purpose in the Session header (Spec #510). An
	// empty text takes the edit back.
	srv.Handle("POST /api/sessions/{id}/purpose", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Text string `json:"text"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			server.WriteError(w, http.StatusBadRequest, `send {"text": "…"}`)
			return
		}
		noContent(w, d.sessions.SetPurpose(r.PathValue("id"), req.Text))
	})

	// The user's edit of what Do it here added to a Feature's scope (#575),
	// beside the Ticket's Purpose in the Session header. An empty text
	// removes the addition.
	srv.Handle("POST /api/sessions/{id}/purpose-addition", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Text string `json:"text"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			server.WriteError(w, http.StatusBadRequest, `send {"text": "…"}`)
			return
		}
		noContent(w, d.sessions.SetPurposeAddition(r.PathValue("id"), req.Text))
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

	// Attach a Loose Session to a Feature of its own Project (#571), with
	// feature the Feature's id on the board. The Project is the Session's,
	// so a Feature of another Project is refused like any other id the
	// board doesn't have.
	srv.Handle("POST /api/sessions/{id}/attach", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Feature string `json:"feature"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.Feature == "" {
			server.WriteError(w, http.StatusBadRequest, `send {"feature": "<the Feature's id on the board>"}`)
			return
		}
		id := r.PathValue("id")
		sessions := d.sessions.List()
		i := slices.IndexFunc(sessions, func(s session.Summary) bool { return s.ID == id })
		if i < 0 {
			writeSessionError(w, session.ErrNotFound)
			return
		}
		p, ok := d.projects.Get(sessions[i].Project)
		if !ok {
			server.WriteError(w, http.StatusNotFound, "no such Project")
			return
		}
		board, read := d.boards.read(p.Path, false)
		if !read {
			server.WriteError(w, http.StatusBadGateway, "fh can't read the Features of "+p.Name+": "+board.Note)
			return
		}
		fi := slices.IndexFunc(board.Features, func(f tracker.Feature) bool { return f.ID == req.Feature })
		if fi < 0 {
			server.WriteError(w, http.StatusBadRequest, featureRef(req.Feature)+" is not a Feature of "+p.Name+". Pick one of the Project's Features.")
			return
		}
		// A Shipped Feature takes no more work; the picker leaves it out.
		if feature := board.Features[fi]; feature.Closed {
			server.WriteError(w, http.StatusConflict, featureRef(req.Feature)+" "+feature.Title+" is closed, so it takes no more work. Pick an open Feature.")
			return
		}
		if err := d.sessions.Attach(id, req.Feature); err != nil {
			writeSessionError(w, err)
			return
		}
		// The Feature's title is the Purpose now (Spec #510), from the board
		// just read; a Purpose the user typed stays.
		if text, source := linkPurpose(board, tracker.Link{Feature: req.Feature}); text != "" {
			_ = d.sessions.PurposeFromTracker(id, text, source) // fails only for a Session closed meanwhile
		}
		w.WriteHeader(http.StatusNoContent)
	})

	// Detach makes a Session the user attached Loose again.
	srv.Handle("POST /api/sessions/{id}/detach", func(w http.ResponseWriter, r *http.Request) {
		noContent(w, d.sessions.Detach(r.PathValue("id")))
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

// featureRef names a Feature id in a message the way its tracker does: "#12"
// for a GitHub Spec, the folder name for a local one.
func featureRef(id string) string {
	if _, err := strconv.Atoi(id); err == nil {
		return "#" + id
	}
	return id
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
	var startRefused *starter.RefusedError
	var refused *worktree.RefusedError
	switch {
	case errors.As(err, &startRefused), errors.As(err, &refused), errors.Is(err, session.ErrChoice),
		errors.Is(err, session.ErrNotOffered), errors.Is(err, session.ErrQueuedVerb), errors.Is(err, session.ErrPurposeLong),
		errors.Is(err, errRefusedAction):
		server.WriteError(w, http.StatusBadRequest, err.Error())
	case errors.Is(err, session.ErrNotFound), errors.Is(err, session.ErrNoRequest), errors.Is(err, session.ErrNoItem):
		server.WriteError(w, http.StatusNotFound, err.Error())
	case errors.Is(err, session.ErrNoQueued), errors.Is(err, session.ErrNoTurn), errors.Is(err, session.ErrNotRunning), errors.Is(err, session.ErrWorktreeUse),
		errors.Is(err, session.ErrAnswered), errors.Is(err, session.ErrConfirm), errors.Is(err, session.ErrNoReopen),
		errors.Is(err, session.ErrNotExited), errors.Is(err, session.ErrRemoving), errors.Is(err, session.ErrFolderGone),
		errors.Is(err, session.ErrNotIdea), errors.Is(err, session.ErrIdeaLinked),
		errors.Is(err, session.ErrHasFeature), errors.Is(err, session.ErrIsIdea),
		errors.Is(err, session.ErrNotAttached), errors.Is(err, session.ErrStartedFrom), errors.Is(err, session.ErrNoRefused),
		errors.Is(err, session.ErrNoAddition), errors.Is(err, session.ErrWritingNote), errors.Is(err, session.ErrNoteBusy):
		server.WriteError(w, http.StatusConflict, err.Error())
	default:
		server.WriteError(w, http.StatusInternalServerError, err.Error())
	}
}
