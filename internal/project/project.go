// Package project keeps the user's Projects: the git repos added to fh, saved
// in projects.toml, each with its Worktrees as last read from git.
package project

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/BurntSushi/toml"

	"github.com/philipsahli/fullharness/internal/fileutil"
	"github.com/philipsahli/fullharness/internal/gitremote"
	"github.com/philipsahli/fullharness/internal/tracker"
	"github.com/philipsahli/fullharness/internal/worktree"
)

// fileName is written only by fh. The user's config.toml stays untouched,
// because rewriting TOML would drop the user's comments (#3).
const fileName = "projects.toml"

// Project is one added repo, as tabs see it.
type Project struct {
	Path string `json:"path"`
	Name string `json:"name"`
	// Missing means the folder is gone (moved, deleted, unmounted). The
	// Project stays listed, with no Worktrees and no git calls, until it
	// comes back or the user removes it; fh never removes it on its own.
	Missing bool `json:"missing"`
	// URL is the repo's GitHub page, from its origin remote; empty when
	// origin is missing or not on GitHub, and the UI shows plain text.
	URL string `json:"url,omitempty"`
	// Tracker is the kind of its Issue tracker (tracker.Detect), "" for a
	// missing folder.
	Tracker string `json:"tracker,omitempty"`
	// FetchError is git's message when fh's last `git fetch` of the
	// Project failed, "" after one that worked or before the first. The
	// refs stay as the last good fetch left them; each Worktree's FetchedAt
	// says when that was.
	FetchError string              `json:"fetchError,omitempty"`
	Worktrees  []worktree.Worktree `json:"worktrees"`
	Settings
}

// Settings are what the user set for a Project in fh; projects.toml keeps
// them.
type Settings struct {
	// Autopilot: fh starts the next step of the Project's Features in
	// Roadmap Now by itself (ADR-0009).
	Autopilot bool `json:"autopilot" toml:"autopilot,omitempty"`
	// Agent is the Agent Autopilot starts; empty means Claude Code.
	Agent string `json:"agent,omitempty" toml:"agent,omitempty"`
	// AutopilotTurns is how many Autopilot turns run at once, one per
	// Feature (ADR-0020): 1 to MaxAutopilotTurns. Zero in projects.toml, or
	// no key, is DefaultAutopilotTurns; a Project the Registry returns
	// always has the number that applies.
	AutopilotTurns int `json:"autopilotTurns" toml:"autopilotTurns,omitempty"`
	// UIPaths are the paths that make up the Project's screens: a PR that
	// changes a file under one stops at Screenshot review (ADR-0014).
	// Empty means DefaultUIPaths.
	UIPaths []string `json:"uiPaths,omitempty" toml:"uiPaths,omitempty"`
}

// DefaultAutopilotTurns is not the maximum, because each turn is an Agent
// and its test runs, and tests fail on a busy machine (ADR-0020).
// AutopilotTurns in web/src/Autopilot.tsx offers 1 to MaxAutopilotTurns.
const (
	DefaultAutopilotTurns = 2
	MaxAutopilotTurns     = 4
)

// autopilotTurns is the AutopilotTurns that apply: the default for none,
// and the nearest allowed number for one edited by hand in projects.toml.
func (s Settings) autopilotTurns() int {
	if s.AutopilotTurns == 0 {
		return DefaultAutopilotTurns
	}
	return min(max(s.AutopilotTurns, 1), MaxAutopilotTurns)
}

// DefaultUIPaths are a Project's UI paths until the user sets them:
// fullharness's own screens.
var DefaultUIPaths = []string{"web/src/**"}

// ScreenPaths are the Project's UI paths, or DefaultUIPaths.
func (s Settings) ScreenPaths() []string {
	if len(s.UIPaths) == 0 {
		return DefaultUIPaths
	}
	return s.UIPaths
}

// Registry is the list of Projects. It is safe for concurrent use.
type Registry struct {
	file     string
	onChange func([]Project)
	created  func(path string) bool // whether fh created a Worktree
	linked   Linked

	// change serialises Add, Remove, Refresh and setPRs including their
	// onChange call, so tabs get events in the order the changes happened
	// and an older git read never overwrites a newer one.
	change sync.Mutex

	mu       sync.Mutex // guards projects for readers, and the PR fields below
	projects []Project

	// PRs come from gh, which can take seconds, so they are fetched in a
	// goroutine and never while change is held: a turn end refreshes
	// before the next Queued message is sent, and must not wait on gh.
	prs      func(ctx context.Context, repo string) ([]tracker.PR, bool)
	known    map[string][]tracker.PR // repo → its PRs from the last gh read that worked
	fetching map[string]bool         // repo → a PR fetch is running
	again    map[string]bool         // repo → fetch once more when the running one ends
	closed   bool                    // Close was called: no new fetches
	fetches  sync.WaitGroup
	stop     context.CancelFunc // ends ctx, which stops running gh calls
	ctx      context.Context

	// git fetches, started by FetchAll; they share fetches, ctx and closed
	// with the PR fetches.
	beforeFetch  func(repo string)
	gitFetching  map[string]chan struct{} // repo → its running git fetch, closed when it ends
	fetchFailure map[string]fetchFailure  // repo → its last fetch, if it failed
	fetchedOK    map[string]time.Time     // repo → when its last good fetch ended
}

// Linked reports whether a Session, live or Exited, is linked to the
// Worktree at path, and with busy why removing the Worktree can't close
// it (a Session that is Starting or Working), nil when it can.
type Linked func(path string) (linked bool, busy error)

// stored is projects.toml: one [[project]] table per Project.
type stored struct {
	Project []storedProject `toml:"project"`
}

type storedProject struct {
	Path string `toml:"path"`
	Settings
}

// Open loads projects.toml from dir. created reports whether fh created a
// Worktree (those aren't Agent worktrees); linked whether a Session is
// linked to one. onChange gets the new list after every change, for pushing
// to tabs.
func Open(dir string, created func(path string) bool, linked Linked, onChange func([]Project)) (*Registry, error) {
	r := &Registry{file: filepath.Join(dir, fileName), onChange: onChange, created: created, linked: linked,
		known: map[string][]tracker.PR{}, fetching: map[string]bool{}, again: map[string]bool{},
		gitFetching: map[string]chan struct{}{}, fetchFailure: map[string]fetchFailure{}, fetchedOK: map[string]time.Time{}}
	r.ctx, r.stop = context.WithCancel(context.Background())
	var s stored
	if _, err := toml.DecodeFile(r.file, &s); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, fmt.Errorf("read %s: %w", r.file, err)
	}
	for _, p := range s.Project {
		r.projects = append(r.projects, r.read(p.Path, p.Settings))
	}
	return r, nil
}

// ReadPRs makes every later read of a GitHub Project start a background
// fetch of its PRs from prs: a repo's PRs, and false when gh couldn't read
// them; prs stops when ctx ends. When a fetch works, each Worktree on a branch gets its Pull
// request, or NoPR, and onChange is called if that changed something. It
// is set after Open, so starting fh waits for no gh call; the first
// Refresh, when a tab connects, starts the first fetch.
func (r *Registry) ReadPRs(prs func(ctx context.Context, repo string) ([]tracker.PR, bool)) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.prs = prs
}

// FetchPRs starts a background fetch of the PRs of the Project at repo,
// for a caller that knows they changed, such as a board refresh that just
// re-read gh.
func (r *Registry) FetchPRs(repo string) {
	r.fetchPRs(repo)
}

// SetPRs puts prs, read from gh a moment ago, on repo's Worktrees now, for a
// caller that must not answer before the Worktrees show them, such as a
// merge (#290): the next Worktree removal then sees the PR merged.
func (r *Registry) SetPRs(repo string, prs []tracker.PR) {
	r.setPRs(repo, prs)
}

// Close stops new PR fetches, cancels the running ones and waits for them
// to end, so none calls onChange after fh stopped and a hung gh doesn't
// hold up quitting.
func (r *Registry) Close() {
	r.mu.Lock()
	r.closed = true
	r.mu.Unlock()
	r.stop()
	r.fetches.Wait()
}

// List returns the current Projects, never nil, so it encodes as [].
func (r *Registry) List() []Project {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]Project{}, r.projects...)
}

// Get returns the Project at path.
func (r *Registry) Get(path string) (Project, bool) {
	for _, p := range r.List() {
		if p.Path == path {
			return p, true
		}
	}
	return Project{}, false
}

// ErrExists means the repo is already a Project.
var ErrExists = errors.New("this git repository is already a Project")

// Add adds the git repo containing path. It returns a
// *worktree.RefusedError for a path that isn't a repo, or ErrExists.
func (r *Registry) Add(path string) (Project, error) {
	top, err := worktree.TopLevel(path)
	if err != nil {
		return Project{}, err
	}
	r.change.Lock()
	defer r.change.Unlock()
	if slices.ContainsFunc(r.List(), func(q Project) bool { return q.Path == top }) {
		return Project{}, ErrExists
	}
	p := r.read(top, Settings{})
	if err := r.set(append(r.List(), p), true); err != nil {
		return Project{}, err
	}
	return p, nil
}

// ErrNotFound means no Project has that path.
var ErrNotFound = errors.New("no Project with that path")

// Remove drops the Project at path from fh. The repo on disk is untouched.
func (r *Registry) Remove(path string) error {
	r.change.Lock()
	defer r.change.Unlock()
	list := r.List()
	i := slices.IndexFunc(list, func(p Project) bool { return p.Path == path })
	if i < 0 {
		return ErrNotFound
	}
	r.mu.Lock()
	delete(r.known, path)
	delete(r.fetchFailure, path)
	delete(r.fetchedOK, path)
	r.mu.Unlock()
	return r.set(slices.Delete(list, i, i+1), true)
}

// AutopilotChange is a change of a Project's Autopilot settings: the
// switch, the Agent and AutopilotTurns. A nil one stays as it is.
type AutopilotChange struct {
	On    *bool
	Agent *string
	Turns *int
}

// SetAutopilot makes change to the Project at path and saves it.
func (r *Registry) SetAutopilot(path string, change AutopilotChange) error {
	return r.update(path, func(s *Settings) {
		if change.On != nil {
			s.Autopilot = *change.On
		}
		if change.Agent != nil {
			s.Agent = *change.Agent
		}
		if change.Turns != nil {
			s.AutopilotTurns = *change.Turns
		}
	})
}

// SetUIPaths sets the Project's UI paths and saves them; none means
// DefaultUIPaths.
func (r *Registry) SetUIPaths(path string, paths []string) error {
	return r.update(path, func(s *Settings) { s.UIPaths = paths })
}

func (r *Registry) update(path string, change func(*Settings)) error {
	r.change.Lock()
	defer r.change.Unlock()
	list := r.List()
	i := slices.IndexFunc(list, func(p Project) bool { return p.Path == path })
	if i < 0 {
		return ErrNotFound
	}
	change(&list[i].Settings)
	return r.set(list, true)
}

// Refresh re-reads every Project from git and calls onChange only if
// something changed, so idle tabs get no traffic.
func (r *Registry) Refresh() {
	r.change.Lock()
	defer r.change.Unlock()
	old := r.List()
	fresh := make([]Project, len(old))
	for i, p := range old {
		fresh[i] = r.read(p.Path, p.Settings)
	}
	if reflect.DeepEqual(old, fresh) {
		return
	}
	// The paths and settings didn't change, so projects.toml stays as it is.
	_ = r.set(fresh, false) // returns an error only when saving
}

// Relabel recomputes each Worktree's Removal and Inside without calling
// git, for when a Session was added or closed, and tells onChange if one
// changed.
func (r *Registry) Relabel() {
	r.change.Lock()
	defer r.change.Unlock()
	old := r.List()
	fresh := make([]Project, len(old))
	for i, p := range old {
		p.Worktrees = slices.Clone(p.Worktrees)
		r.label(p.Worktrees)
		fresh[i] = p
	}
	if !reflect.DeepEqual(old, fresh) {
		_ = r.set(fresh, false) // returns an error only when saving
	}
}

// label sets the parts of a Project's Worktrees that depend on Sessions:
// Removal, and Inside for each Agent worktree.
func (r *Registry) label(wts []worktree.Worktree) {
	var held []string // folders of Worktrees with a Session
	for _, w := range wts {
		if linked, _ := r.linked(w.Path); !w.Agent && linked {
			held = append(held, w.Path)
		}
	}
	for i := range wts {
		w := &wts[i]
		w.Removal, w.Recheck = r.removal(*w)
		w.Inside = ""
		if !w.Agent {
			continue
		}
		// The innermost one wins, for a Session in the main tree that
		// holds a Worktree with its own Session.
		for _, h := range held {
			if strings.HasPrefix(w.Path, h+string(filepath.Separator)) && len(h) > len(w.Inside) {
				w.Inside = h
			}
		}
	}
}

// removal says why fh won't remove w, or "" when it would: only a Worktree
// fh created, with nothing on it that could be lost (#1, story 20).
// Everything but the Session rules comes from git. recheck is set when the
// reason is one the remove request settles itself (#566): the branch isn't
// merged as of the last fetch, which the request fetches and checks again,
// or a linked Session that the request closes.
func (r *Registry) removal(w worktree.Worktree) (reason string, recheck bool) {
	linked, busy := r.linked(w.Path)
	switch {
	case w.Main:
		return "the main tree is the Project itself; fh never removes it", false
	case w.Agent:
		return "fh never removes an Agent worktree", false
	case w.Missing:
		return "the Worktree's folder is gone", false
	case w.Locked:
		return worktree.ReasonLocked, false
	case w.Uncommitted > 0:
		return "it has " + worktree.UncommittedFiles(w.Uncommitted), false
	case w.Base == "":
		return "no main branch to check the merge against", false
	case busy != nil:
		return busy.Error(), false
	case !w.IsMerged():
		return "its branch isn't merged into " + w.Base, true
	case linked:
		return ReasonLinked, true
	}
	return "", false
}

// ReasonLinked is the Removal of a Worktree that only a linked Session
// keeps: Remove closes that Session in the same step.
const ReasonLinked = "a Session is linked to it; Remove closes the Session"

// set replaces the list, saves projects.toml if save, and tells onChange.
// The caller holds r.change.
func (r *Registry) set(list []Project, save bool) error {
	if save {
		if err := r.write(list); err != nil {
			return err
		}
	}
	r.mu.Lock()
	r.projects = list
	r.mu.Unlock()
	r.onChange(append([]Project{}, list...))
	return nil
}

// write saves the Project paths to projects.toml.
func (r *Registry) write(list []Project) error {
	var s stored
	for _, p := range list {
		s.Project = append(s.Project, storedProject{Path: p.Path, Settings: p.Settings})
	}
	var buf bytes.Buffer
	if err := toml.NewEncoder(&buf).Encode(s); err != nil {
		return err
	}
	return fileutil.WriteAtomic(r.file, buf.Bytes())
}

// read builds a Project's current state from git, with its settings.
func (r *Registry) read(path string, settings Settings) Project {
	settings.AutopilotTurns = settings.autopilotTurns()
	p := Project{Path: path, Name: filepath.Base(path), Worktrees: []worktree.Worktree{}, Settings: settings}
	if info, err := os.Stat(path); err != nil || !info.IsDir() {
		p.Missing = true
		return p
	}
	p.Tracker, _ = tracker.Detect(path)
	r.mu.Lock()
	failed, fetchFailed := r.fetchFailure[path]
	r.mu.Unlock()
	p.FetchError = failed.message
	// A folder that is no longer a git repository lists no Worktrees; the
	// user sees an empty Project and can remove it.
	if wts, err := worktree.List(path, r.created); err == nil {
		p.Worktrees = wts
	}
	if fetchFailed {
		// The failed fetch emptied FETCH_HEAD; the refs are the good one's.
		for i := range p.Worktrees {
			p.Worktrees[i].FetchedAt = failed.goodAt
		}
	}
	if g, ok := gitremote.ParseGitHub(worktree.Origin(path)); ok {
		p.URL = g.URL()
		// A branch links only if origin has it, so the link doesn't 404 for
		// a branch that was never pushed.
		remote := worktree.RemoteBranches(path)
		for i := range p.Worktrees {
			if b := p.Worktrees[i].Branch; b != "" && remote[b] {
				p.Worktrees[i].URL = g.BranchURL(b)
			}
		}
		// The last known PRs stay until the fetch brings new ones, so a
		// refresh doesn't make the PR links blink.
		r.mu.Lock()
		prs, ok := r.known[path]
		r.mu.Unlock()
		if ok {
			withPRs(p.Worktrees, prs)
		}
		r.fetchPRs(path)
	}
	// After the PRs: a PR merged at HEAD makes a Worktree removable.
	r.label(p.Worktrees)
	return p
}

// fetchPRs reads repo's PRs in a goroutine, unless a fetch for repo is
// already running: then that one runs once more when it ends, so a caller
// that knows the PRs changed still gets a read that starts after its call,
// and concurrent refreshes start no second gh call.
func (r *Registry) fetchPRs(repo string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.prs == nil || r.closed {
		return
	}
	if r.fetching[repo] {
		r.again[repo] = true
		return
	}
	r.fetching[repo] = true
	r.fetches.Add(1)
	read := r.prs
	go func() {
		defer r.fetches.Done()
		for {
			if prs, ok := read(r.ctx, repo); ok && r.ctx.Err() == nil {
				r.setPRs(repo, prs)
			}
			r.mu.Lock()
			if !r.again[repo] {
				delete(r.fetching, repo)
				r.mu.Unlock()
				return
			}
			delete(r.again, repo)
			r.mu.Unlock()
		}
	}()
}

// setPRs keeps prs as repo's known PRs and puts them on its Worktrees,
// telling onChange if that changed one. Until the first fetch that works,
// Worktrees carry neither PR nor NoPR, so the UI doesn't claim "No PR yet"
// when it can't know; after that a failed fetch leaves the last known PRs.
func (r *Registry) setPRs(repo string, prs []tracker.PR) {
	r.change.Lock()
	defer r.change.Unlock()
	list := r.List()
	i := slices.IndexFunc(list, func(p Project) bool { return p.Path == repo })
	if i < 0 {
		return // removed while gh ran
	}
	r.mu.Lock()
	r.known[repo] = prs
	r.mu.Unlock()
	p := list[i]
	p.Worktrees = slices.Clone(p.Worktrees)
	withPRs(p.Worktrees, prs)
	for j := range p.Worktrees {
		p.Worktrees[j].Removal, p.Worktrees[j].Recheck = r.removal(p.Worktrees[j])
	}
	if reflect.DeepEqual(list[i], p) {
		return
	}
	list[i] = p
	_ = r.set(list, false) // returns an error only when saving
}

// withPRs gives each Worktree on a branch its Pull request among prs, or
// NoPR when it has none.
func withPRs(wts []worktree.Worktree, prs []tracker.PR) {
	for i := range wts {
		wts[i].PR, wts[i].NoPR = nil, false
		if wts[i].Branch == "" {
			continue
		}
		if pr, ok := tracker.BranchPR(prs, wts[i].Branch); ok {
			wts[i].PR = &pr
		} else {
			wts[i].NoPR = true
		}
	}
}
