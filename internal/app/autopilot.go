package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"

	"github.com/philipsahli/fullharness/internal/agent"
	"github.com/philipsahli/fullharness/internal/autopilot"
	"github.com/philipsahli/fullharness/internal/classify"
	"github.com/philipsahli/fullharness/internal/project"
	"github.com/philipsahli/fullharness/internal/server"
	"github.com/philipsahli/fullharness/internal/starter"
	"github.com/philipsahli/fullharness/internal/tracker"
	"github.com/philipsahli/fullharness/internal/worktree"
)

// defaultAutopilotAgent is the Agent Autopilot starts in a Project that
// names none (#107).
const defaultAutopilotAgent = "claude"

// newAutopilot builds Autopilot on fh's own parts: the board as tabs see
// it, and Sessions started the way the board's buttons start them.
// maxTurns is max_turns in config.toml. changed runs after Autopilot's
// history changed. updateBranch, conflict and fixConflict are
// autopilot.Deps' UpdateBranch, Conflict and FixConflict.
func newAutopilot(d sessionDeps, b *boards, prc *prChanges, c *classify.Classifier, maxTurns int, changed func(),
	updateBranch func(project, feature, ticket string, pr int) (bool, error),
	conflict func(project, feature, ticket string, pr int) (autopilot.ConflictState, error),
	fixConflict func(project, feature, ticket string, pr int) (string, error)) (*autopilot.Runner, error) {
	return autopilot.New(autopilot.Deps{
		UpdateBranch: updateBranch,
		Conflict:     conflict,
		FixConflict:  fixConflict,
		ScreenReview: func(path string, t tracker.Ticket) (stops, ok bool) {
			p, found := d.projects.Get(path)
			if !found {
				return false, false
			}
			return screenReview(b.ctx, prc, p, t)
		},
		Projects: func() []autopilot.Project { return autopilotProjects(d.projects) },
		TurnLimit: func(path string) int {
			p, _ := d.projects.Get(path)
			return p.AutopilotTurns // 0 for a Project just removed, which counts as 1
		},
		MaxTurns: maxTurns,
		Board: func(path string, refresh bool) ([]tracker.Feature, bool) {
			board, ok := b.read(path, refresh)
			tracker.Derive(board.Features, d.sessions.Links(path))
			return board.Features, ok
		},
		Sessions: d.sessions,
		Start: func(s autopilot.Start) (string, error) {
			if s.Resume {
				p, ok := d.projects.Get(s.Project)
				if !ok {
					return "", errors.New("no such Project")
				}
				return d.startResume(p, s.Agent, s.Skill, s.Ref, s.Branch, s.Link, true)
			}
			// A note is a fix the user asked for at Screenshot review: no
			// review follows it until #587 is built.
			prompt, err := d.startPrompt(s.Project, s.Agent, s.Skill, s.Ref, s.Note == "")
			if err != nil {
				return "", err
			}
			link := s.Link
			prompt = withReviewNote(prompt, s.Skill, s.Note)
			req := starter.Request{Project: s.Project, Agent: s.Agent, Prompt: prompt, Link: &link, Autopilot: true}
			branch := s.Branch
			if branch == "" {
				branch = featureBranch(s.Project, s.Link.Feature)
			}
			req.Worktree, req.Branch = d.worktreeFor(s.Project, branch)
			sum, err := d.start.Start(req)
			return sum.ID, err
		},
		FollowUp: func(id, skill, ref, note string) error {
			if skill == autopilot.SkillRework {
				return d.sessions.Prompt(id, autopilot.ReworkPrompt(ref))
			}
			det, err := d.sessions.Get(id)
			if err != nil {
				return err
			}
			prompt, err := d.skillPrompt(det.Agent, skill, ref)
			if err != nil {
				return err
			}
			if skill == autopilot.SkillFix {
				prompt += "\n\n" + autopilot.TurnEndNote
			}
			return d.sessions.Prompt(id, withReviewNote(prompt, skill, note))
		},
		FeatureWorktree: func(path, feature string) string {
			wt, _ := d.worktreeFor(path, featureBranch(path, feature))
			return wt
		},
		Branch: func(path, branch string) (autopilot.BranchState, bool) {
			head, err := worktree.BranchHead(path, branch)
			if err != nil {
				return autopilot.BranchState{}, false // gone since the board read
			}
			st := autopilot.BranchState{Head: head}
			if p, ok := d.projects.Get(path); ok {
				// Git checks a branch out in one Worktree at most.
				for _, w := range p.Worktrees {
					if w.Branch == branch && !w.Missing {
						st.Worktree, st.Agent = w.Path, w.Agent
					}
				}
			}
			return st, true
		},
		Classify: c.Classify,
		Paused:   d.updating,
		Load:     func(r *autopilot.Record) error { return d.state.Autopilot(r) },
		Save:     func(r autopilot.Record) error { return d.state.SetAutopilot(r) },
		Changed:  changed,
		Log:      d.log,
	})
}

// resumeNote ends the prompt of a resume (ADR-0017): the branch has the
// Agent's earlier work, which a new Session doesn't know about.
const resumeNote = "\n\nThis Ticket's branch already has commits, and no Session works on it: " +
	"continue from the commits already on this branch."

// checksNote and prNote end an implement prompt fh sends (#752): the skill
// stops at a commit, so without them the Agent asks whether to open the PR,
// or for the merge. Other Projects may lack the two commands they name.
const (
	checksNote = "\n\nRun this repo's full checks (`make check`, if it has that)"
	prNote     = " before you open the PR. " +
		"Open the PR without asking once they pass, then wait for its CI (`scripts/wait-ci.sh <PR number>`, if the repo has it). " +
		"Put open questions and the decisions you made in the PR description, not in your last message. " +
		"Don't merge the PR and don't ask for the merge: fh offers it to the user."
)

// ownReviewNote is for a turn whose next step is Autopilot's review: the
// implement skill's own review would check the same diff twice.
const ownReviewNote = "\n\nSkip the skill's code-review step: fh runs the review next."

// buildNote is what an implement prompt in project says about reaching a PR
// and ending the turn. reviewed says that Autopilot reviews the PR next.
// Without a GitHub remote there is no PR, so no review of fh's either: the
// skill's own review stays.
func buildNote(project string, reviewed bool) string {
	if !tracker.HasGitHubRemote(project) {
		return checksNote + ". " + autopilot.TurnEndNote
	}
	note := checksNote + prNote + " " + autopilot.TurnEndNote
	if reviewed {
		note += ownReviewNote
	}
	return note
}

// startPrompt is the prompt of an fh start of skill on ref with Agent
// agentID in project: the skill's command, and for implement the screenshot
// note and the build note. reviewed says that Autopilot reviews the result,
// so the Agent doesn't. It keeps .fh/ out of git first, where the
// screenshots go.
func (d sessionDeps) startPrompt(project, agentID, skill, ref string, reviewed bool) (string, error) {
	prompt, err := d.skillPrompt(agentID, skill, ref)
	if err != nil {
		return "", err
	}
	if err := excludeFh(project); err != nil {
		d.log.Warn("add .fh/ to .git/info/exclude failed", "project", project, "err", err)
	}
	if strings.HasPrefix(skill, "implement") {
		prompt += screenshotNote + buildNote(project, reviewed)
	}
	return prompt, nil
}

// startResume is the one start of a resume of a Branch with no Session
// (ADR-0017): Autopilot's for a Feature in Now (byAutopilot), and the
// Inbox's Resume (#564). It runs skill on ref with the continue note on
// branch, through startOnBranch: in the branch's Worktree, or in a new one
// on the branch. The Inbox's Resume starts the user's Session (userResumes),
// which Autopilot doesn't review.
func (d sessionDeps) startResume(p project.Project, agentID, skill, ref, branch string, link tracker.Link, byAutopilot bool) (string, error) {
	prompt, err := d.startPrompt(p.Path, agentID, skill, ref, byAutopilot)
	if err != nil {
		return "", err
	}
	by := userResumes
	if byAutopilot {
		by = autopilotAsks
	}
	id, _, err := d.startOnBranch(p, branch, prompt+resumeNote, &link, by, "")
	return id, err
}

// skillPrompt is the prompt that runs skill on ref with Agent agentID, as
// the board's buttons write it.
func (d sessionDeps) skillPrompt(agentID, skill, ref string) (string, error) {
	a, ok := d.start.Agent(agentID)
	if !ok {
		return "", errors.New("no Agent " + agentID)
	}
	cmd, _, err := d.start.SkillCommand(a, skill)
	if err != nil {
		return "", err
	}
	return cmd + " " + ref, nil
}

// withReviewNote adds the user's note to a revision's prompt (ADR-0014),
// so the Agent knows what to change: a Reject at Approve spec for
// SkillRevise, Request changes at Screenshot review for SkillFix (#227).
// No note leaves the prompt as the board's buttons write it.
func withReviewNote(prompt, skill, note string) string {
	switch {
	case note == "":
		return prompt
	case skill == autopilot.SkillFix:
		return prompt + "\n\nThe user looked at this Ticket's screens at Screenshot review and asked for changes. " +
			"Change them as their note says, push to the same PR, and save a new PNG screenshot of each changed screen under " +
			screenshotDir + "/ in this Worktree:\n\n" + note
	default:
		return prompt + "\n\nThe user rejected this Spec at Approve spec. Revise it with their note:\n\n" + note
	}
}

// featureBranchPrefix starts the branch of a Feature's Worktree.
const featureBranchPrefix = "fh/feature-"

// featureBranch is the branch of the Worktree where a turn of feature with
// no Ticket branch runs (to-tickets, retro, a Spec's revision), so the doc
// PRs of two Features never mix (ADR-0020). "" keeps the main tree for a
// Project on the local tracker: its .scratch files live there, uncommitted,
// and fh reads the board from there, so a skill writing them in another
// Worktree would write where fh never looks.
func featureBranch(project, feature string) string {
	if kind, _ := tracker.Detect(project); kind != tracker.KindGitHub || feature == "" {
		return ""
	}
	return featureBranchPrefix + feature
}

// worktreeFor picks where a step runs: the main tree for no branch, the
// branch's Worktree when it has one, else a new Worktree on the branch,
// which worktree.Create makes on the branch if it exists already (its
// Worktree's folder is gone, or it never had one) or else on a new branch.
func (d sessionDeps) worktreeFor(project, branch string) (wt, onBranch string) {
	if branch == "" {
		return project, ""
	}
	if p, ok := d.projects.Get(project); ok {
		for _, w := range p.Worktrees {
			if w.Branch == branch && !w.Missing && !w.Agent {
				return w.Path, ""
			}
		}
	}
	return "", branch
}

func autopilotProjects(reg *project.Registry) []autopilot.Project {
	var out []autopilot.Project
	for _, p := range reg.List() {
		if !p.Autopilot || p.Missing {
			continue
		}
		a := p.Agent
		if a == "" {
			a = defaultAutopilotAgent
		}
		out = append(out, autopilot.Project{Path: p.Path, Agent: a})
	}
	return out
}

// registerAutopilotRoutes adds the per-Project switch, its Agent and its
// turns at once. A request changes only what it names, so a tab that shows
// an older state changes nothing else. With Autopilot on, a change looks at
// the Project at once rather than at the next tick.
func registerAutopilotRoutes(srv *server.Server, reg *project.Registry, agents []agent.Definition, pilot *autopilot.Runner, background func(func(context.Context))) {
	srv.Handle("POST /api/projects/autopilot", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Path string `json:"path"`
			// Each is nil when the caller leaves the setting as it is.
			On    *bool   `json:"on"`
			Agent *string `json:"agent"`
			Turns *int    `json:"autopilotTurns"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.Path == "" {
			server.WriteError(w, http.StatusBadRequest, `send {"path": "…", "on": true | false, "agent": "…", "autopilotTurns": 1 to 4}`)
			return
		}
		path := strings.TrimSpace(req.Path)
		logAbout(w, path)
		if req.Agent != nil && *req.Agent != "" && !slices.ContainsFunc(agents, func(a agent.Definition) bool { return a.ID == *req.Agent }) {
			server.WriteError(w, http.StatusBadRequest, "no Agent "+*req.Agent)
			return
		}
		if req.Turns != nil && (*req.Turns < 1 || *req.Turns > project.MaxAutopilotTurns) {
			server.WriteError(w, http.StatusBadRequest, fmt.Sprintf("autopilotTurns is 1 to %d, not %d", project.MaxAutopilotTurns, *req.Turns))
			return
		}
		switch err := reg.SetAutopilot(path, project.AutopilotChange{On: req.On, Agent: req.Agent, Turns: req.Turns}); {
		case errors.Is(err, project.ErrNotFound):
			server.WriteError(w, http.StatusNotFound, err.Error())
			return
		case err != nil:
			server.WriteError(w, http.StatusInternalServerError, err.Error())
			return
		}
		w.WriteHeader(http.StatusNoContent)
		for _, p := range autopilotProjects(reg) {
			if p.Path == req.Path {
				background(func(context.Context) { pilot.Step(p, true) })
			}
		}
	})
}

// registerUIPathsRoute sets a Project's UI paths: the paths whose change
// stops a PR at Screenshot review (ADR-0014). An empty list goes back to
// the default.
func registerUIPathsRoute(srv *server.Server, reg *project.Registry) {
	srv.Handle("POST /api/projects/ui-paths", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Path    string   `json:"path"`
			UIPaths []string `json:"uiPaths"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.Path == "" {
			server.WriteError(w, http.StatusBadRequest, `send {"path": "…", "uiPaths": ["web/src/**", …]}`)
			return
		}
		path := strings.TrimSpace(req.Path)
		logAbout(w, path)
		var paths []string
		for _, p := range req.UIPaths {
			if p = strings.TrimSpace(p); p != "" {
				paths = append(paths, p)
			}
		}
		switch err := reg.SetUIPaths(path, paths); {
		case errors.Is(err, project.ErrNotFound):
			server.WriteError(w, http.StatusNotFound, err.Error())
		case err != nil:
			server.WriteError(w, http.StatusInternalServerError, err.Error())
		default:
			w.WriteHeader(http.StatusNoContent)
		}
	})
}

// registerAutopilotHistoryRoute shows what Autopilot did per Feature (#112),
// for the Loop view (#114); ?project= narrows it to one Project.
func registerAutopilotHistoryRoute(srv *server.Server, pilot *autopilot.Runner) {
	srv.Handle("GET /api/autopilot", func(w http.ResponseWriter, r *http.Request) {
		server.WriteJSON(w, http.StatusOK, map[string]any{"features": pilot.History(r.URL.Query().Get("project"))})
	})
}
