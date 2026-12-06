package tracker

import (
	"path"
	"slices"
	"strings"
)

// PR is one pull request as `gh pr list --json` returns it (FetchPRs).
type PR struct {
	Number      int    `json:"number"`
	Title       string `json:"title"`
	HeadRefName string `json:"headRefName"`
	// HeadRefOid is the head commit whose checks Checks are: the one commit
	// fh merges (`--match-head-commit`, ADR-0016).
	HeadRefOid string  `json:"headRefOid"`
	Body       string  `json:"body"`
	State      string  `json:"state"` // OPEN, CLOSED or MERGED
	IsDraft    bool    `json:"isDraft"`
	URL        string  `json:"url"`
	Checks     []Check `json:"statusCheckRollup"`
	// MergeStateStatus is GitHub's word for how the PR stands to its base
	// branch; fh reads BEHIND and DIRTY from it (ADR-0016).
	MergeStateStatus string `json:"mergeStateStatus"`
	// Updated: fh updated the PR's branch and the new checks haven't
	// finished. gh doesn't say it; FetchPRs sets it from fh's own updates.
	Updated bool `json:"-"`
	// Files are the paths the PR changes. `pr list` doesn't read them;
	// FetchPRChanges does, for the one PR that needs them (#226).
	Files []string `json:"-"`
}

// NoVisibleUIChange in a PR's description says the PR changes no screen,
// even when it changes a file under a UI path (AGENTS.md, ADR-0014).
const NoVisibleUIChange = "No visible UI change"

// ChangesScreen reports whether p stops at Screenshot review: it changes
// a file under one of uiPaths and its description doesn't say
// NoVisibleUIChange. A path ending in /** covers everything under it; any
// other path is a file or folder name, or a path.Match pattern.
func (p PR) ChangesScreen(uiPaths []string) bool {
	if strings.Contains(p.Body, NoVisibleUIChange) {
		return false
	}
	return slices.ContainsFunc(p.Files, func(f string) bool {
		return slices.ContainsFunc(uiPaths, func(pat string) bool { return underPath(f, pat) })
	})
}

func underPath(file, pat string) bool {
	pat = strings.TrimPrefix(strings.TrimSpace(pat), "./")
	if dir, ok := strings.CutSuffix(pat, "/**"); ok {
		return strings.HasPrefix(file, dir+"/")
	}
	if file == pat || strings.HasPrefix(file, strings.TrimSuffix(pat, "/")+"/") {
		return true
	}
	ok, _ := path.Match(pat, file) // a bad pattern matches nothing
	return ok
}

// Check is one item of a PR's check rollup: a CheckRun (GitHub Actions)
// has Status and Conclusion, a StatusContext (commit status) has State.
type Check struct {
	Name       string `json:"name"`    // a CheckRun's name
	Context    string `json:"context"` // a StatusContext's name
	Status     string `json:"status"`
	Conclusion string `json:"conclusion"`
	State      string `json:"state"`
}

// CheckResult is one check by name with its result, as the Merge dialog
// lists it.
type CheckResult struct {
	Name   string `json:"name"`
	Result string `json:"result"` // ChecksPassed, ChecksFailed or ChecksRunning
}

// CheckResults are p's checks one by one, in gh's order.
func (p PR) CheckResults() []CheckResult {
	out := []CheckResult{}
	for _, c := range p.Checks {
		out = append(out, CheckResult{Name: c.Name + c.Context, Result: c.result()})
	}
	return out
}

// PR states (GLOSSARY.md, PR state), as fh serves them.
const (
	PRDraft  = "draft"
	PROpen   = "open"
	PRMerged = "merged"
	PRClosed = "closed"
)

// Checks results, as fh serves them; empty means the PR has no checks.
const (
	ChecksPassed  = "passed"
	ChecksFailed  = "failed"
	ChecksRunning = "running"
)

// PRRecord is a Pull request as the UI gets it: no GitHub-specific rules
// are left for the client.
type PRRecord struct {
	Number int    `json:"number"`
	URL    string `json:"url"`
	State  string `json:"state"`  // a PR state: PRDraft, PROpen, PRMerged or PRClosed
	Checks string `json:"checks"` // ChecksPassed, ChecksFailed, ChecksRunning or empty
	// Head is the PR's head commit: a Worktree at that commit lost nothing
	// once the PR is merged.
	Head string `json:"head,omitempty"`
	// Merge is MergeDirty, MergeBehind or MergeUpdated for an Open PR that
	// waits on its branch, else empty.
	Merge string `json:"merge,omitempty"`
}

// What keeps an Open PR from Merge on the side of its branch (ADR-0016).
const (
	// MergeBehind: the branch is behind its base and the repo merges only
	// up-to-date branches, so the PR shows Update branch in place of Merge.
	MergeBehind = "behind"
	// MergeUpdated: fh updated the branch and the new checks haven't
	// finished, so Merge isn't back yet.
	MergeUpdated = "updated"
	// MergeDirty: the branch conflicts with its base, so the PR shows Ask
	// the Agent to fix and never Merge or Update branch.
	MergeDirty = "dirty"
)

// Record is p as the UI gets it.
func (p PR) Record() PRRecord {
	return PRRecord{Number: p.Number, URL: p.URL, State: p.state(), Checks: p.checks(), Head: p.HeadRefOid, Merge: p.merge()}
}

func (p PR) merge() string {
	switch {
	case p.state() != PROpen:
		return ""
	case p.MergeStateStatus == "DIRTY":
		return MergeDirty
	case p.Updated:
		return MergeUpdated
	case p.MergeStateStatus == "BEHIND":
		return MergeBehind
	}
	return ""
}

// Unmerged: p is Open or Draft, the only PRs that count as work in progress
// for Stage and Startable.
func (p PR) Unmerged() bool {
	return p.State == "OPEN"
}

func (p PR) state() string {
	switch {
	case p.State == "MERGED":
		return PRMerged
	case p.State == "CLOSED":
		return PRClosed
	case p.IsDraft:
		return PRDraft
	default:
		return PROpen
	}
}

// checks takes the rollup as one result (#127): any failed check wins,
// then any still running, else passed; empty when there are no checks.
func (p PR) checks() string {
	if len(p.Checks) == 0 {
		return ""
	}
	results := make([]string, len(p.Checks))
	for i, c := range p.Checks {
		results[i] = c.result()
	}
	for _, r := range []string{ChecksFailed, ChecksRunning} {
		if slices.Contains(results, r) {
			return r
		}
	}
	return ChecksPassed
}

// result is c's own result: failed, running or passed.
func (c Check) result() string {
	switch {
	case c.failed():
		return ChecksFailed
	case c.running():
		return ChecksRunning
	}
	return ChecksPassed
}

// failed: a CheckRun's conclusion, or a StatusContext's state, says it
// failed. ERROR and STARTUP_FAILURE are GitHub's other words for a failed
// run, so they count too.
func (c Check) failed() bool {
	switch c.Conclusion + c.State {
	case "FAILURE", "CANCELLED", "TIMED_OUT", "ACTION_REQUIRED", "STARTUP_FAILURE", "ERROR":
		return true
	}
	return false
}

// running: a CheckRun that hasn't completed (queued, in progress, waiting
// or pending), or a StatusContext that is pending or expected.
func (c Check) running() bool {
	if c.State != "" {
		return c.State == "PENDING" || c.State == "EXPECTED"
	}
	return c.Status != "COMPLETED"
}

// linkPRs sets t.PRs to the records of the prs that linked keeps, newest
// (highest number) first, and t.UnmergedPR when one of them is Open or Draft.
// PRs is never nil, so the UI can tell "No PR yet" from a list.
func (t *Ticket) linkPRs(prs []PR, linked func(PR) bool) {
	t.PRs = []PRRecord{}
	t.UnmergedPR = false
	for _, p := range prs {
		if linked(p) {
			t.PRs = append(t.PRs, p.Record())
			t.UnmergedPR = t.UnmergedPR || p.Unmerged()
		}
	}
	slices.SortFunc(t.PRs, func(a, b PRRecord) int { return b.Number - a.Number })
}

// BranchPR is the Pull request of branch among prs (GLOSSARY.md: it
// belongs to the Session whose Worktree has that branch): the Open or Draft
// one if any, else the most recent; ok is false when branch has none.
func BranchPR(prs []PR, branch string) (r PRRecord, ok bool) {
	var best PR
	for _, p := range prs {
		if p.HeadRefName != branch {
			continue
		}
		unmergedWins := p.Unmerged() && !best.Unmerged()
		newer := p.Unmerged() == best.Unmerged() && p.Number > best.Number
		if !ok || unmergedWins || newer {
			best, ok = p, true
		}
	}
	return best.Record(), ok
}
