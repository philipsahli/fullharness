// Package worktree reads a Project's git Worktrees by running git and parsing
// its porcelain output. Only Create and Remove change a repo's files or
// branches, and only when the user asked; Fetch updates its origin/* refs.
package worktree

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/philipsahli/fullharness/internal/gitcache"
	"github.com/philipsahli/fullharness/internal/tracker"
)

// Worktree is one git worktree of a Project, as tabs see it.
type Worktree struct {
	Path   string `json:"path"`
	Branch string `json:"branch"` // empty when HEAD is detached
	// Head is the commit checked out, as git last listed it.
	Head string `json:"head"`
	// URL is the branch's GitHub page, set by package project only when
	// origin is on GitHub and origin/<Branch> exists as of the last fetch.
	URL string `json:"url,omitempty"`
	// PR is the branch's Pull request, set by package project from gh. NoPR
	// says gh was read and the branch has none; with neither set, fh
	// doesn't know (no GitHub origin, gh failed, or HEAD is detached).
	PR   *tracker.PRRecord `json:"pr,omitempty"`
	NoPR bool              `json:"noPR,omitempty"`
	// Main is the Project's own tree, the first entry git reports.
	Main bool `json:"main"`
	// Agent marks a Worktree fh didn't create (and isn't the main tree); fh
	// never starts a Session in one or removes it.
	Agent bool `json:"agent"`
	// Inside is, for an Agent worktree whose folder lies inside the folder
	// of a Worktree with a Session (such as Claude Code's
	// .claude/worktrees/agent-*), that Worktree's path; the rail lists it
	// under the Session (ADR 0019). Package project fills it in, because
	// it depends on Sessions.
	Inside string `json:"inside,omitempty"`
	// Missing means git still lists the Worktree but its folder is gone
	// (`git worktree prune` would drop it). Its counts stay zero.
	Missing bool `json:"missing"`
	// Locked: `git worktree lock` holds it, and git refuses to remove it.
	Locked bool `json:"locked,omitempty"`
	// Uncommitted counts changed, staged and untracked files.
	Uncommitted int `json:"uncommitted"`
	// Ahead and Behind count commits against Base: origin's default branch
	// when the repo has a remote, else the local default branch. With a
	// remote they are only as fresh as FetchedAt: fh fetches a GitHub
	// Project every 5 minutes, not on each read.
	Ahead  int    `json:"ahead"`
	Behind int    `json:"behind"`
	Base   string `json:"base"` // empty when no default branch was found
	// Merge says whether Base has everything on HEAD, and how. It is read
	// only for Worktrees fh created, the only ones it offers to remove.
	Merge Merge `json:"merge"`
	// Removal is why fh won't remove the Worktree, or "" when it would.
	// Package project fills it in, because it depends on Sessions.
	Removal string `json:"removal"`
	// Recheck says the remove request settles Removal itself, so Remove
	// is offered: the branch isn't merged as of the last fetch (the request
	// fetches and checks again), or a linked Session blocks it that the
	// request closes (#566).
	Recheck bool `json:"recheck,omitempty"`
	// FetchedAt is the last `git fetch` in this repo, nil if never.
	FetchedAt *time.Time `json:"fetchedAt"`
}

// Merge is how much of a Worktree's work its Base already has.
type Merge string

const (
	// NotMerged: HEAD has commits Base lacks, or fh didn't check.
	NotMerged Merge = ""
	// Merged: the branch has commits of its own and Base has them all, as
	// the same commits, as rebased copies (`git cherry`), or as one squash
	// commit with the same change.
	Merged Merge = "merged"
	// NoOwnCommits: HEAD is still where the branch was created.
	NoOwnCommits Merge = "no-own-commits"
	// InBase: HEAD is part of Base, but without a reflog fh can't tell a
	// fast-forward merge from a branch that never had commits.
	InBase Merge = "in-base"
)

// List returns every Worktree of the repo at repo, main tree first.
// created reports whether fh created the Worktree at a path.
func List(repo string, created func(path string) bool) ([]Worktree, error) {
	wts, err := listed(repo)
	if err != nil {
		return nil, err
	}
	base := defaultBase(repo)
	fetchedAt := LastFetch(repo)
	// Two git calls per Worktree, plus one or two for the merge check of
	// fh's own Worktrees (more when HEAD or the base moved); run Worktrees in
	// parallel so a refresh of 20 stays well under #3's 1 s target (measured
	// before the merge check, on an M-series Mac with small repositories:
	// about 480 ms one by one, 185 ms in parallel).
	sem := make(chan struct{}, parallelGit)
	var wg sync.WaitGroup
	var usedMu sync.Mutex
	used := map[string]bool{} // mergeCache keys this List read
	defer func() { mergeCache.keep(repo, used) }()
	for i := range wts {
		w := &wts[i]
		w.Main = i == 0
		w.Agent = i != 0 && !created(w.Path)
		w.Base = base
		w.FetchedAt = fetchedAt
		if _, err := os.Stat(w.Path); err != nil {
			w.Missing = true
			continue
		}
		wg.Go(func() {
			sem <- struct{}{}
			defer func() { <-sem }()
			// These fail only if the folder vanishes mid-refresh; the next
			// refresh marks it Missing, so zeros are fine meanwhile.
			w.Uncommitted, _ = uncommitted(w.Path)
			if base == "" {
				return
			}
			var err error
			// Both stay false on an error: zero ahead from a failed read
			// must not offer removal.
			if w.Ahead, w.Behind, err = aheadBehind(w.Path, base); err != nil || w.Main || w.Agent {
				return
			}
			if w.Ahead == 0 {
				w.Merge = inBase(w.Path, w.Branch)
				return
			}
			key, merged := mergedAhead(repo, w.Path, "HEAD", base)
			if merged {
				w.Merge = Merged
			}
			if key != "" {
				usedMu.Lock()
				used[key] = true
				usedMu.Unlock()
			}
		})
	}
	wg.Wait()
	return wts, nil
}

// listed reads `git worktree list --porcelain`: each Worktree's path,
// head, branch and lock, main tree first.
func listed(repo string) ([]Worktree, error) {
	out, err := run(repo, "worktree", "list", "--porcelain")
	if err != nil {
		return nil, err
	}
	var wts []Worktree
	sc := bufio.NewScanner(bytes.NewReader(out))
	for sc.Scan() {
		line := sc.Text()
		switch {
		case strings.HasPrefix(line, "worktree "):
			wts = append(wts, Worktree{Path: strings.TrimPrefix(line, "worktree ")})
		case len(wts) == 0:
		case strings.HasPrefix(line, "HEAD "):
			wts[len(wts)-1].Head = strings.TrimPrefix(line, "HEAD ")
		case strings.HasPrefix(line, "branch "):
			wts[len(wts)-1].Branch = strings.TrimPrefix(line, "branch refs/heads/")
		case line == "locked" || strings.HasPrefix(line, "locked "):
			wts[len(wts)-1].Locked = true
		}
	}
	return wts, nil
}

// parallelGit caps concurrent git processes per repo.
const parallelGit = 8

// defaultBase is origin's default branch: origin/HEAD when set (by clone,
// or by fetch since git 2.48), else origin/main or origin/master. Without a
// remote it is local main, else local master, else "".
func defaultBase(repo string) string {
	// Every Worktree refresh and board read asks; git is asked again only
	// when a candidate ref changed. A failed git call shows as no base, as
	// before, and the next read asks git again.
	base, _ := gitcache.Get(repo, "default-base", gitcache.DefaultBranchFiles, func() (string, error) { return readDefaultBase(repo) })
	return base
}

func readDefaultBase(repo string) (string, error) {
	// One git call instead of up to five. for-each-ref lists only the
	// candidates that exist, and origin/HEAD with the ref it points to.
	out, err := run(repo, "for-each-ref", "--format=%(refname) %(symref)",
		"refs/remotes/origin/HEAD", "refs/remotes/origin/main", "refs/remotes/origin/master",
		"refs/heads/main", "refs/heads/master")
	if err != nil {
		return "", err
	}
	have := map[string]string{}
	for line := range strings.Lines(string(out)) {
		ref, target, _ := strings.Cut(strings.TrimSpace(line), " ")
		have[ref] = target
	}
	if target := have["refs/remotes/origin/HEAD"]; target != "" {
		return strings.TrimPrefix(target, "refs/remotes/"), nil
	}
	for _, ref := range []string{"remotes/origin/main", "remotes/origin/master", "heads/main", "heads/master"} {
		if _, ok := have["refs/"+ref]; ok {
			return strings.TrimPrefix(strings.TrimPrefix(ref, "remotes/"), "heads/"), nil
		}
	}
	return "", nil
}

// LastFetch is FETCH_HEAD's time in the repo's shared git folder, nil when
// there is none. git empties FETCH_HEAD when a fetch fails, so an empty one
// is no fetch: the refs are from an earlier one, whose time is gone.
func LastFetch(repo string) *time.Time {
	dir, err := gitcache.CommonDir(repo)
	if err != nil {
		return nil
	}
	info, err := os.Stat(filepath.Join(dir, "FETCH_HEAD"))
	if err != nil || info.Size() == 0 {
		return nil
	}
	t := info.ModTime().UTC()
	return &t
}

// uncommitted counts the lines of `git status --porcelain`: one per changed,
// staged or untracked file (a rename is one line).
func uncommitted(dir string) (int, error) {
	out, err := run(dir, "status", "--porcelain=v1")
	if err != nil {
		return 0, err
	}
	n := 0
	for _, line := range strings.Split(string(out), "\n") {
		if line != "" {
			n++
		}
	}
	return n, nil
}

// aheadBehind counts commits on HEAD but not base, and on base but not HEAD.
func aheadBehind(dir, base string) (ahead, behind int, err error) {
	out, err := run(dir, "rev-list", "--left-right", "--count", base+"...HEAD")
	if err != nil {
		return 0, 0, err
	}
	// Output is "<left: only in base>\t<right: only in HEAD>".
	if _, err := fmt.Sscan(string(out), &behind, &ahead); err != nil {
		return 0, 0, fmt.Errorf("parse rev-list output %q: %w", out, err)
	}
	return ahead, behind, nil
}

// inBase tells, for a HEAD that is part of base, a fresh branch from a
// fast-forward merge: a branch still at the oldest entry of its reflog
// never had commits of its own. Without a reflog (detached HEAD, reflogs
// turned off, or the entries expired) it can't tell, and says InBase.
func inBase(dir, branch string) Merge {
	if branch == "" {
		return InBase
	}
	out, err := run(dir, "log", "-g", "--format=%H", "refs/heads/"+branch, "--")
	entries := strings.Fields(string(out))
	if err != nil || len(entries) == 0 {
		return InBase
	}
	head, err := run(dir, "rev-parse", "HEAD")
	if err != nil {
		return InBase
	}
	if entries[len(entries)-1] == strings.TrimSpace(string(head)) {
		return NoOwnCommits
	}
	return Merged
}

// IsMerged is the one rule for whether a branch at head is merged
// (ADR-0017), which the Board's ahead count (BranchesAhead), Remove
// Worktree and so Autopilot's Startable all read: its PR pr is Merged and
// head is the PR's head commit, or local, the check against the base, says
// base has head's work. A commit after the PR's head commit leaves it to
// local, so unpushed work never counts as merged.
func IsMerged(local Merge, head string, pr *tracker.PRRecord) bool {
	if local != NotMerged {
		return true
	}
	return pr != nil && pr.State == tracker.PRMerged && pr.Head != "" && pr.Head == head
}

// IsMerged applies the one rule to w, with the PR package project gave it.
func (w Worktree) IsMerged() bool {
	return IsMerged(w.Merge, w.Head, w.PR)
}

// mergedAhead reports whether base has all of head's commits although head
// is ahead of it: as rebased copies, or as one squash commit. The answer
// is cached per head and base commit pair, which can't change; key is
// that pair, "" when it couldn't be read.
func mergedAhead(repo, dir, head, base string) (key string, merged bool) {
	out, err := run(dir, "rev-parse", head, base)
	if err != nil {
		return "", false
	}
	key = strings.Join(strings.Fields(string(out)), " ")
	if v, ok := mergeCache.get(repo, key); ok {
		return key, v
	}
	merged = baseHasWork(dir, head, base)
	mergeCache.put(repo, key, merged)
	return key, merged
}

// baseHasWork reports whether base has head's work although head is ahead
// of it: as rebased copies, or as one squash commit.
func baseHasWork(dir, head, base string) bool {
	return rebaseMerged(dir, head, base) || squashMerged(dir, head, base)
}

// rebaseMerged reports whether every commit on head has a copy with the
// same patch on base, which is what GitHub's "Rebase and merge" leaves:
// `git cherry` marks those "-" and the rest "+".
func rebaseMerged(dir, head, base string) bool {
	out, err := run(dir, "cherry", base, head)
	if err != nil || len(bytes.TrimSpace(out)) == 0 {
		return false
	}
	for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		if strings.HasPrefix(line, "+") {
			return false
		}
	}
	return true
}

// squashMerged reports whether a commit on base since head branched off has
// the same patch as all of head's work together, which is what a squash
// merge (GitHub's "Squash and merge") leaves behind. Patch IDs are compared
// without writing to the repo; a squash commit that also changed other
// files, or resolved a conflict, doesn't match.
func squashMerged(dir, head, base string) bool {
	mb, err := run(dir, "merge-base", base, head)
	if err != nil {
		return false
	}
	fork := strings.TrimSpace(string(mb))
	// The user's diff settings must not change the patch: no external
	// diff tool, textconv filter, colour or signature lines.
	plain := []string{"--no-ext-diff", "--no-textconv", "--no-color"}
	diff, err := run(dir, append(append([]string{"diff"}, plain...), fork, head)...)
	if err != nil || len(diff) == 0 {
		return false
	}
	own, err := runStdin(dir, diff, "patch-id", "--stable")
	if err != nil {
		return false
	}
	id, _, _ := strings.Cut(strings.TrimSpace(string(own)), " ")
	if id == "" {
		return false
	}
	log, err := run(dir, append(append([]string{"log", "-p", "--no-merges", "--no-show-signature", "--format=commit %H"}, plain...), fork+".."+base)...)
	if err != nil {
		return false
	}
	theirs, err := runStdin(dir, log, "patch-id", "--stable")
	if err != nil {
		return false
	}
	for _, line := range strings.Split(string(theirs), "\n") {
		if other, _, _ := strings.Cut(line, " "); other == id {
			return true
		}
	}
	return false
}

// mergeCache holds mergedAhead's answers per repo. List keeps only the
// keys it read, so entries for commits no Worktree is on any more go.
var mergeCache = &answerCache{byRepo: map[string]map[string]bool{}}

// branchCache holds readBranchesAhead's checks against base per repo, apart
// from mergeCache: each drops the keys its own reader didn't use, so one
// shared map would lose the other's keys on every read.
var branchCache = &answerCache{byRepo: map[string]map[string]bool{}}

// branchReads holds one mutex per repo for readBranchesAhead.
var branchReads sync.Map

type answerCache struct {
	mu     sync.Mutex
	byRepo map[string]map[string]bool
}

func (c *answerCache) get(repo, key string) (v, ok bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	v, ok = c.byRepo[repo][key]
	return v, ok
}

func (c *answerCache) put(repo, key string, v bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.byRepo[repo] == nil {
		c.byRepo[repo] = map[string]bool{}
	}
	c.byRepo[repo][key] = v
}

// keep drops repo's entries that aren't in used.
func (c *answerCache) keep(repo string, used map[string]bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for k := range c.byRepo[repo] {
		if !used[k] {
			delete(c.byRepo[repo], k)
		}
	}
	if len(c.byRepo[repo]) == 0 {
		delete(c.byRepo, repo)
	}
}

// run runs git in dir and returns stdout. The error carries git's stderr.
func run(dir string, args ...string) ([]byte, error) {
	return runStdin(dir, nil, args...)
}

// runStdin is run with stdin, for git commands that read a patch.
func runStdin(dir string, stdin []byte, args ...string) ([]byte, error) {
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	if stdin != nil {
		cmd.Stdin = bytes.NewReader(stdin)
	}
	// Background reads like `git status` may otherwise refresh .git/index,
	// writing to the user's repo and contending for its lock with the
	// user's own git commands; fh only reads.
	cmd.Env = append(os.Environ(), "GIT_OPTIONAL_LOCKS=0")
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("git %s: %w: %s", strings.Join(args, " "), err, strings.TrimSpace(stderr.String()))
	}
	return out, nil
}

// RemoteBranches returns the branches origin had at the last fetch, read
// from the local refs/remotes/origin/ refs in one git call, with no network.
// It is empty when the repo has no such refs or git fails.
func RemoteBranches(repo string) map[string]bool {
	branches := map[string]bool{}
	out, err := run(repo, "for-each-ref", "--format=%(refname)", "refs/remotes/origin/")
	if err != nil {
		return branches
	}
	for line := range strings.Lines(string(out)) {
		name := strings.TrimPrefix(strings.TrimSpace(line), "refs/remotes/origin/")
		if name != "" && name != "HEAD" {
			branches[name] = true
		}
	}
	return branches
}

// Origin returns the URL of the repo's origin remote, or "" when it has none.
// It reads the local config only; there is no network call. git is asked
// again only when the repo's config changed. A failed git call shows as no
// origin, and the next call asks git again.
func Origin(repo string) string {
	url, _ := gitcache.Get(repo, "origin-url", gitcache.ConfigFiles, func() (string, error) {
		out, err := run(repo, "remote", "get-url", "origin")
		// git exits with 2 when the remote doesn't exist (git-remote(1)):
		// that is an answer to keep, not a failed call.
		var exit *exec.ExitError
		if errors.As(err, &exit) && exit.ExitCode() == 2 {
			return "", nil
		}
		if err != nil {
			return "", err
		}
		return strings.TrimSpace(string(out)), nil
	})
	return url
}

// RefusedError explains why fh refused what the user typed: a path that
// can't become a Project, or a branch a new Worktree can't use. Its
// message is shown to the user as is.
type RefusedError struct{ Reason string }

func (e *RefusedError) Error() string { return e.Reason }

// TopLevel returns the top folder of the git repo containing path, so a
// subfolder adds its repo. A linked worktree is refused: it belongs to its
// main repo, which lists it anyway.
func TopLevel(path string) (string, error) {
	if info, err := os.Stat(path); err != nil || !info.IsDir() {
		return "", &RefusedError{Reason: path + " is not a folder"}
	}
	out, err := run(path, "rev-parse", "--path-format=absolute", "--show-toplevel", "--git-dir", "--git-common-dir")
	if err != nil {
		// --show-toplevel fails in a bare repository, which has no working
		// folder for a Session to run in.
		if bare, err := run(path, "rev-parse", "--is-bare-repository"); err == nil && strings.TrimSpace(string(bare)) == "true" {
			return "", &RefusedError{Reason: path + " is a bare git repository; add a clone with a working folder"}
		}
		return "", &RefusedError{Reason: path + " is not a git repository"}
	}
	lines := strings.Split(strings.TrimSpace(string(out)), "\n")
	if len(lines) != 3 {
		return "", fmt.Errorf("git rev-parse in %s: unexpected output %q", path, out)
	}
	top, gitDir, commonDir := lines[0], lines[1], lines[2]
	if gitDir != commonDir {
		// The common dir of a linked worktree is the main repo's .git folder.
		main := filepath.Dir(commonDir)
		return "", &RefusedError{Reason: fmt.Sprintf("%s is a worktree of %s; add that instead", top, main)}
	}
	return top, nil
}

// NewPath is where Create puts the Worktree for branch: next to the
// Project's folder, in <project>.worktrees/<branch>, so the Project's own
// tree stays clean (#1, story 19).
func NewPath(repo, branch string) string {
	return filepath.Join(filepath.Dir(repo), filepath.Base(repo)+".worktrees", filepath.FromSlash(branch))
}

// Create adds a Worktree on branch at NewPath and returns its path.
//   - A local branch is checked out as it is, with its commits. A Worktree
//     on it whose folder is gone still holds the branch in git, and git
//     refuses a second checkout, so Create drops that registration first.
//   - A branch only on origin, as of the last fetch (a PR opened by hand on
//     another machine), gets a local branch that tracks origin's.
//   - Any other name becomes a new branch from the same base ahead/behind
//     uses, so a new Worktree starts from what is shipped, not from whatever
//     the main tree has checked out. It doesn't track that base: a plain
//     `git push` should create the branch upstream, not push to main.
//
// Git checks a branch out in one Worktree at most, so a branch checked out
// in another Worktree whose folder exists, the main tree included, is
// refused with its path.
func Create(repo, branch string) (string, error) {
	if _, err := run(repo, "check-ref-format", "--branch", branch); err != nil {
		return "", &RefusedError{Reason: fmt.Sprintf("%q is not a valid branch name", branch)}
	}
	local := localBranch(repo, branch)
	if local {
		if err := freeBranch(repo, branch); err != nil {
			return "", err
		}
	}
	path := NewPath(repo, branch)
	if _, err := os.Stat(path); err == nil {
		return "", &RefusedError{Reason: path + " already exists"}
	}
	var args []string
	switch {
	case local:
		args = []string{"worktree", "add", "-q", path, branch}
	case hasRef(repo, "refs/remotes/origin/"+branch):
		args = []string{"worktree", "add", "-q", "--track", "-b", branch, path, "origin/" + branch}
	default:
		args = []string{"worktree", "add", "-q", "--no-track", "-b", branch, path}
		if base := defaultBase(repo); base != "" {
			args = append(args, base)
		}
	}
	if _, err := run(repo, args...); err != nil {
		return "", err
	}
	return path, nil
}

// freeBranch refuses branch when a Worktree whose folder exists has it
// checked out, and drops the registration of one whose folder is gone.
func freeBranch(repo, branch string) error {
	out, err := run(repo, "worktree", "list", "--porcelain")
	if err != nil {
		return err
	}
	var path string
	for line := range strings.Lines(string(out)) {
		line = strings.TrimRight(line, "\n")
		if p, ok := strings.CutPrefix(line, "worktree "); ok {
			path = p
			continue
		}
		if line != "branch refs/heads/"+branch {
			continue
		}
		if _, err := os.Stat(path); err == nil {
			return &RefusedError{Reason: fmt.Sprintf("branch %q is checked out in %s; pick that Worktree instead", branch, path)}
		}
		if _, err := run(repo, "worktree", "remove", "--force", path); err != nil {
			return err
		}
	}
	return nil
}

// localBranch reports whether the repo has a local branch named branch.
func localBranch(repo, branch string) bool {
	return hasRef(repo, "refs/heads/"+branch)
}

// HasBranch reports whether branch exists locally or, as of the last fetch,
// on origin: whether Create would check out an existing branch.
func HasBranch(repo, branch string) bool {
	return localBranch(repo, branch) || hasRef(repo, "refs/remotes/origin/"+branch)
}

// BranchHead returns the commit local branch points at. It reads every
// local branch's head in one git call, and asks git again only when a
// local branch moved (gitcache, the rule BranchesAhead uses for the
// branches it lists). The Inbox asks for every Branch with no Session of
// every Project on each status look; one git call each took about 0.9 s a
// look for 30 branches on a Mac (#664 review).
func BranchHead(repo, branch string) (string, error) {
	files := append(slices.Clone(gitcache.RefStores), "refs/heads/")
	heads, err := gitcache.Get(repo, "branch-heads", files, func() (map[string]string, error) {
		out, err := run(repo, "for-each-ref", "--format=%(refname) %(objectname)", "refs/heads/")
		if err != nil {
			return nil, err // not kept: the next call asks git again
		}
		m := map[string]string{}
		for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
			if ref, head, ok := strings.Cut(line, " "); ok {
				m[strings.TrimPrefix(ref, "refs/heads/")] = head
			}
		}
		return m, nil
	})
	if err != nil {
		return "", err
	}
	head, ok := heads[branch]
	if !ok {
		return "", fmt.Errorf("no local branch %s in %s", branch, repo)
	}
	return head, nil
}

func hasRef(repo, ref string) bool {
	_, err := run(repo, "rev-parse", "--verify", "-q", ref)
	return err == nil
}

// BranchesAhead lists the repo's local branches that have commits the
// Project's base doesn't and that aren't merged by IsMerged, for the
// board's Implementing Stage: a branch whose PR among prs is Merged at its
// head, or whose commits base has as rebased copies or one squash commit,
// is left out. One for-each-ref call counts them all (git 2.41+); older git
// falls back to one rev-list per branch.
//
// Every board read asks; git is asked again only when a local branch or
// the base moved. Commits never change, so the counts and the check
// against base can't change otherwise. prs can, so they are applied to
// the cached list on each call.
func BranchesAhead(repo string, prs []tracker.PR) []string {
	base := defaultBase(repo)
	if base == "" {
		return nil
	}
	baseRef := "refs/heads/" + base
	if strings.HasPrefix(base, "origin/") {
		baseRef = "refs/remotes/" + base
	}
	files := append(slices.Clone(gitcache.RefStores), "refs/heads/", baseRef)
	// A failed git call shows as no branch ahead, as before, and the next
	// board read asks git again.
	cached, _ := gitcache.Get(repo, "branches-ahead "+base, files, func() ([]aheadBranch, error) { return readBranchesAhead(repo, base) })
	var ahead []string
	for _, b := range cached {
		local := NotMerged
		if b.merged {
			local = Merged
		}
		var pr *tracker.PRRecord
		if r, ok := tracker.BranchPR(prs, b.name); ok {
			pr = &r
		}
		if !IsMerged(local, b.head, pr) {
			ahead = append(ahead, b.name)
		}
	}
	return ahead
}

// aheadBranch is a local branch with commits base doesn't have: its name,
// head commit, and whether base has its work all the same (baseHasWork).
type aheadBranch struct {
	name, head string
	merged     bool
}

func readBranchesAhead(repo, base string) ([]aheadBranch, error) {
	// The list is read again after any ref change and at least every
	// gitcache.MaxAge, and a read of many old branches can take longer than
	// MaxAge, so the list alone was never reused. The check against base
	// costs about six git calls per branch, among them a `git log -p` of
	// base since the fork, so it is kept per head and base commit pair,
	// which can't change (#663). One read per repo at a time: board reads
	// often come at once (at start, after a ref change), and each would
	// check the same new pairs.
	mu, _ := branchReads.LoadOrStore(repo, &sync.Mutex{})
	mu.(*sync.Mutex).Lock()
	defer mu.(*sync.Mutex).Unlock()
	out, err := run(repo, "rev-parse", base)
	if err != nil {
		return nil, err
	}
	baseCommit := strings.TrimSpace(string(out))
	used := map[string]bool{}
	defer func() { branchCache.keep(repo, used) }()
	var ahead []aheadBranch
	add := func(name, head string) {
		key := head + " " + baseCommit
		used[key] = true
		merged, ok := branchCache.get(repo, key)
		if !ok {
			merged = baseHasWork(repo, head, base)
			branchCache.put(repo, key, merged)
		}
		ahead = append(ahead, aheadBranch{name: name, head: head, merged: merged})
	}
	if out, err := run(repo, "for-each-ref", "--format=%(refname:short) %(objectname) %(ahead-behind:"+base+")", "refs/heads/"); err == nil {
		for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
			// "<branch> <head> <ahead> <behind>"
			if f := strings.Fields(line); len(f) == 4 && f[2] != "0" {
				add(f[0], f[1])
			}
		}
		return ahead, nil
	}
	out, err = run(repo, "for-each-ref", "--format=%(refname:short) %(objectname)", "refs/heads/")
	if err != nil {
		return nil, err
	}
	// A branch whose count fails is left out, as before, but the error
	// keeps the incomplete list from being reused.
	var failed error
	for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		f := strings.Fields(line)
		if len(f) != 2 {
			continue
		}
		n, err := run(repo, "rev-list", "--count", base+".."+f[1])
		if err != nil {
			failed = err
			continue
		}
		if strings.TrimSpace(string(n)) != "0" {
			add(f[0], f[1])
		}
	}
	return ahead, failed
}

// Ignored lists the top-level entries in the Worktree at path that git
// ignores, such as .env or node_modules, which `git worktree remove`
// deletes along with the folder.
func Ignored(path string) ([]string, error) {
	out, err := run(path, "status", "--porcelain=v1", "-z", "--ignored")
	if err != nil {
		return nil, err
	}
	var top []string
	for _, entry := range strings.Split(string(out), "\x00") {
		name, ok := strings.CutPrefix(entry, "!! ")
		if !ok {
			continue
		}
		first, _, _ := strings.Cut(name, "/")
		if !slices.Contains(top, first) {
			top = append(top, first)
		}
	}
	slices.Sort(top)
	return top, nil
}

// ReasonLocked is why fh won't remove a Worktree that `git worktree lock`
// holds: git refuses it without --force, which fh never passes.
const ReasonLocked = "it is locked (git worktree lock); unlock it first"

// UncommittedFiles is "1 uncommitted file" or "N uncommitted files".
func UncommittedFiles(n int) string {
	if n == 1 {
		return "1 uncommitted file"
	}
	return fmt.Sprintf("%d uncommitted files", n)
}

// Removable reads again what makes Remove fail, so a caller can refuse
// before it closes the Worktree's Sessions (#566): a lock, or uncommitted
// or untracked files. It returns a RefusedError with the reason, nil when
// git would remove the Worktree.
func Removable(repo, path string) error {
	wts, err := listed(repo)
	if err != nil {
		return err
	}
	i := slices.IndexFunc(wts, func(w Worktree) bool { return w.Path == path })
	if i < 0 {
		return &RefusedError{Reason: path + " is not a Worktree of " + repo}
	}
	if wts[i].Locked {
		return &RefusedError{Reason: ReasonLocked}
	}
	n, err := uncommitted(path)
	if err != nil {
		return err
	}
	if n > 0 {
		return &RefusedError{Reason: "it has " + UncommittedFiles(n)}
	}
	return nil
}

// Remove runs `git worktree remove` on the Worktree at path, without
// --force, so git itself refuses one with uncommitted or untracked files
// even if they appeared after fh's checks. The branch stays.
func Remove(repo, path string) error {
	_, err := run(repo, "worktree", "remove", path)
	return err
}

// Commit is one commit as the Discard branch dialog lists it.
type Commit struct {
	SHA     string `json:"sha"` // short
	Subject string `json:"subject"`
}

// Lost lists the commits on the local branch that the Project's base
// doesn't have, newest first: what deleting the branch loses on this
// machine (`git log origin/main..<branch>`). Without a base it lists the
// whole branch.
func Lost(repo, branch string) ([]Commit, error) {
	rng := "refs/heads/" + branch
	if base := defaultBase(repo); base != "" {
		rng = base + ".." + rng
	}
	out, err := run(repo, "log", "--format=%h%x00%s", rng, "--")
	if err != nil {
		return nil, err
	}
	commits := []Commit{}
	for line := range strings.Lines(string(out)) {
		if sha, subject, ok := strings.Cut(strings.TrimRight(line, "\n"), "\x00"); ok {
			commits = append(commits, Commit{SHA: sha, Subject: subject})
		}
	}
	return commits, nil
}

// DeleteBranch deletes the local branch, but only while it still points
// at head, so a commit made after the user saw the list is never lost
// unseen: `git update-ref -d` compares and deletes in one step, which `git
// branch -D` can't. It then drops the branch's config section (its
// upstream), as `git branch -D` does. The branch on origin stays.
func DeleteBranch(repo, branch, head string) error {
	if _, err := run(repo, "update-ref", "-d", "refs/heads/"+branch, head); err != nil {
		return err
	}
	// A branch with no upstream has no section, and git fails on that;
	// either way the branch is gone.
	_, _ = run(repo, "config", "--remove-section", "branch."+branch)
	return nil
}
