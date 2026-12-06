// Package starter starts Sessions. The Start dialog route, Autopilot and
// (later) fh's MCP server (Spec #318) all go through it, so each resolves
// the Agent, creates the Worktree and keeps the Feature link the same way.
package starter

import (
	"log/slog"
	"os"
	"slices"
	"strconv"
	"strings"

	"github.com/philipsahli/fullharness/internal/agent"
	"github.com/philipsahli/fullharness/internal/project"
	"github.com/philipsahli/fullharness/internal/session"
	"github.com/philipsahli/fullharness/internal/state"
	"github.com/philipsahli/fullharness/internal/tracker"
	"github.com/philipsahli/fullharness/internal/worktree"
)

// Starter starts Sessions in fh's Projects.
type Starter struct {
	Projects *project.Registry
	Sessions *session.Manager
	State    *state.Store
	Agents   []agent.Definition
	// Specs lists a Project's Specs for a new Idea's record; ok is false
	// when its tracker can't be read.
	Specs func(project string) (ids []string, ok bool)
	// Purpose is the Purpose a new Session linked to a Feature or Ticket
	// starts with, and its source (session.PurposeTicket or
	// session.PurposeFeature); both empty when the tracker can't be read or
	// doesn't have the link. Nil gives no linked Session a Purpose.
	Purpose func(project string, link tracker.Link) (text, source string)
	Log     *slog.Logger
}

// Request is a Session to start: in an existing Worktree, or in a new one
// on Branch, which may be a new branch or one with no Worktree yet (#327).
type Request struct {
	Project  string
	Worktree string
	Branch   string
	Agent    string
	Prompt   string
	// AutoApprove starts the Agent in its auto mode instead of asking.
	AutoApprove bool
	// Link ties a Session started from the board to its Feature and Ticket.
	Link *tracker.Link
	// Idea names a new Idea (Grill new idea): the Session gets a new
	// Worktree on idea/<slug of the name>, so it takes no Worktree or branch.
	Idea string
	// Autopilot: Autopilot starts it.
	Autopilot bool
	// InAgentWorktree: the user picked Worktree, an Agent worktree, for this
	// one Session (Ask the Agent to fix, #645), so fh starts it there.
	InAgentWorktree bool
	// Notice is shown first in the conversation; may be empty.
	Notice string
}

// Why is the kind of request a Starter refuses.
type Why int

// What a Starter refuses. A caller tells them apart with errors.As and
// RefusedError.Why; the route answers all of them with 400.
const (
	NoProject        Why = iota + 1 // the Project isn't one of fh's
	NoAgent                         // no Agent has that ID
	AgentMissing                    // the Agent isn't installed
	NoSkill                         // the skill isn't installed for the Agent
	BadIdea                         // an Idea's name or its other fields
	WorktreeOrBranch                // neither or both of Worktree and Branch
	NotAWorktree                    // the path isn't a Worktree of the Project
	AgentWorktree                   // the Worktree is an Agent worktree
	FolderGone                      // the Worktree's folder is gone
	BadLink                         // a link without a Feature
)

// RefusedError is a request the Starter refuses before it creates a
// Worktree or starts an Agent. Error() is the reason the user reads.
type RefusedError struct {
	Why    Why
	Reason string
}

func (e *RefusedError) Error() string { return e.Reason }

func refused(why Why, reason string) error { return &RefusedError{Why: why, Reason: reason} }

// Start checks req and starts the Session. Besides a *RefusedError it can
// return a *worktree.RefusedError for a bad or taken branch, and the
// errors of session.Manager.Start.
func (s *Starter) Start(req Request) (session.Summary, error) {
	p, ok := s.Projects.Get(req.Project)
	if !ok {
		return session.Summary{}, refused(NoProject, "no Project at "+req.Project)
	}
	def, ok := s.Agent(req.Agent)
	if !ok {
		return session.Summary{}, refused(NoAgent, "no Agent "+req.Agent)
	}
	if missing := def.Missing(); missing != "" {
		return session.Summary{}, refused(AgentMissing, def.Name+" can't start: "+missing)
	}
	launch := session.Launch{Project: p.Path, Prompt: req.Prompt, AutoApprove: req.AutoApprove, Link: req.Link, Autopilot: req.Autopilot,
		Notice: req.Notice}
	if name := strings.TrimSpace(req.Idea); name != "" {
		branch, ok := tracker.IdeaBranch(name)
		switch {
		case !ok:
			return session.Summary{}, refused(BadIdea, "an Idea's name needs letters or digits")
		case req.Worktree != "" || req.Branch != "":
			return session.Summary{}, refused(BadIdea, "an Idea gets its own Worktree on "+branch+"; leave out worktree and branch")
		case req.Link != nil:
			return session.Summary{}, refused(BadIdea, "an Idea links to its Spec later, once it has one")
		case worktree.HasBranch(p.Path, branch):
			// Checking out an old Idea's branch would mix its grilling into
			// this one.
			return session.Summary{}, refused(BadIdea, "branch "+branch+" already exists; give the Idea another name")
		}
		prompt, err := s.grillPrompt(def, req.Prompt)
		if err != nil {
			return session.Summary{}, err
		}
		req.Branch, launch.Prompt = branch, prompt
		launch.Idea.Name = name
		launch.Idea.KnownSpecs, launch.Idea.SpecsRead = s.Specs(p.Path)
	}
	if (req.Worktree == "") == (req.Branch == "") {
		return session.Summary{}, refused(WorktreeOrBranch, "pick an existing Worktree or a branch, not both")
	}
	wtPath, branch := req.Worktree, req.Branch
	if branch != "" {
		path, err := s.createWorktree(p.Path, branch)
		if err != nil {
			return session.Summary{}, err
		}
		wtPath = path
	} else {
		j := slices.IndexFunc(p.Worktrees, func(w worktree.Worktree) bool { return w.Path == wtPath })
		if j < 0 {
			return session.Summary{}, refused(NotAWorktree, wtPath+" is not a Worktree of "+p.Name)
		}
		switch wt := p.Worktrees[j]; {
		case wt.Agent && !req.InAgentWorktree:
			return session.Summary{}, refused(AgentWorktree, "fh never starts a Session in an Agent worktree")
		case wt.Missing:
			return session.Summary{}, refused(FolderGone, "the Worktree's folder is gone")
		default:
			branch = wt.Branch
		}
	}
	if req.Link != nil && req.Link.Feature == "" {
		return session.Summary{}, refused(BadLink, "a link names the Feature, and the Ticket if any")
	}
	launch.Worktree, launch.Branch = wtPath, branch
	if req.Link != nil && s.Purpose != nil {
		launch.Purpose, launch.PurposeSource = s.Purpose(p.Path, *req.Link)
	}
	return s.Sessions.Start(def, launch)
}

// StartLoose starts a Loose Session in Project project with Agent agent and
// prompt as its first prompt, in a new Worktree on a branch fh picks
// (Start as new Session, #576). The Session gets a new Session's defaults:
// no link and no auto-approve.
func (s *Starter) StartLoose(project, agent string, l Loose) (session.Summary, error) {
	p, ok := s.Projects.Get(project)
	if !ok {
		return session.Summary{}, refused(NoProject, "no Project at "+project)
	}
	prompt := l.Message
	if l.Note != "" {
		prompt = l.Note + "\n\n" + l.Message
	}
	return s.Start(Request{Project: project, Branch: freeBranch(p.Path, tracker.LooseBranch(l.Message)), Agent: agent,
		Prompt: prompt, Notice: l.Notice})
}

// Loose is the first prompt of a Loose Session that StartLoose starts.
type Loose struct {
	// Message is the user's message: it names the branch and ends the
	// prompt.
	Message string
	// Note is the old Session's handoff note (#577), put before Message; may
	// be empty.
	Note string
	// Notice is shown first in the conversation, such as why the note is
	// missing; may be empty.
	Notice string
}

// freeBranch is name, or name-2, name-3 and so on: the first that is no
// branch, here or on origin, and whose Worktree folder does not exist, so
// Create makes a new branch in a new folder. Two clicks at the same moment
// can still pick the same name; then git refuses the second, and the
// caller shows why.
func freeBranch(repo, name string) string {
	branch := name
	for n := 2; worktree.HasBranch(repo, branch) || exists(worktree.NewPath(repo, branch)); n++ {
		branch = name + "-" + strconv.Itoa(n)
	}
	return branch
}

func exists(path string) bool {
	_, err := os.Lstat(path)
	return err == nil
}

// Agent finds an Agent definition by ID.
func (s *Starter) Agent(id string) (agent.Definition, bool) {
	i := slices.IndexFunc(s.Agents, func(a agent.Definition) bool { return a.ID == id })
	if i < 0 {
		return agent.Definition{}, false
	}
	return s.Agents[i], true
}

// GrillSkill is the skill an Idea Session starts with (spec #1, story 74).
const GrillSkill = "grill-with-docs"

// SkillCommand resolves skill to the slash command that runs it for Agent
// a, as the board's buttons do. known is false when none of a's Sessions
// has reported its commands yet; cmd is then "/<skill>", fh's best guess.
// err, a *RefusedError, says the skill isn't installed for a.
func (s *Starter) SkillCommand(a agent.Definition, skill string) (cmd string, known bool, err error) {
	names, known := s.State.Commands(a.ID)
	if !known {
		return "/" + skill, false, nil
	}
	name, ok := findSkill(names, skill)
	if !ok {
		return "", true, refused(NoSkill, "`/"+skill+"` isn't installed for "+a.Name)
	}
	return "/" + name, true, nil
}

// grillPrompt is an Idea Session's starting prompt: the grill skill's
// command, then the prompt sent with the request unless it already starts
// with the command (the board's dialog prefills it).
func (s *Starter) grillPrompt(a agent.Definition, prompt string) (string, error) {
	cmd, _, err := s.SkillCommand(a, GrillSkill)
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
func (s *Starter) createWorktree(repo, branch string) (string, error) {
	path := worktree.NewPath(repo, branch)
	if err := s.State.AddWorktree(path); err != nil {
		return "", err
	}
	if _, err := worktree.Create(repo, branch); err != nil {
		if rmErr := s.State.RemoveWorktree(path); rmErr != nil {
			s.Log.Warn("forget failed worktree", "project", repo, "path", path, "err", rmErr)
		}
		return "", err
	}
	s.Log.Info("worktree created", "project", repo, "path", path)
	s.Projects.Refresh()
	return path, nil
}
