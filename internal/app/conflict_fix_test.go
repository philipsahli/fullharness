package app_test

import (
	"net/http"
	"path/filepath"
	"slices"
	"testing"
	"time"
)

// Conflicts with main and Ask the Agent to fix (#295, ADR-0016): a Ticket
// PR whose mergeStateStatus is DIRTY gets the Inbox item Conflicts with
// main. Ask the Agent to fix sends the rebase turn to the Session in the
// PR's Worktree, or starts one.

const rebasePrompt = "Rebase onto main and resolve the conflicts"

// conflictPR is mergeablePR with its branch in conflict with main.
func conflictPR() map[string]any {
	pr := mergeablePR()
	pr["mergeStateStatus"] = "DIRTY"
	return pr
}

// conflictFh serves mergeIssues and pr through a fake gh, with the fake
// agent running s as the Project's Agent, and adds the repo.
func conflictFh(t *testing.T, s script, pr map[string]any) (*fh, *http.Client, string) {
	t.Helper()
	f, c, repo, _ := conflictFhWithGh(t, s, pr)
	return f, c, repo
}

// conflictFhWithGh is conflictFh; it also returns the fake gh, for a test
// that changes the PR later.
func conflictFhWithGh(t *testing.T, s script, pr map[string]any) (*fh, *http.Client, string, ghFake) {
	t.Helper()
	repo := githubRepo(t)
	g := newFakeGh(t, mergeIssues, []map[string]any{pr}, true)
	f := startFhWithAgent(t, s)
	c := f.authorisedClient()
	f.addProject(c, repo)
	return f, c, repo, g
}

func (f *fh) askFix(c *http.Client, project string, n int) (int, map[string]any) {
	f.t.Helper()
	return f.post(c, "/api/prs/fix-conflicts", map[string]any{"project": project, "number": n})
}

// waitConflictItems waits until the snapshot's Conflicts with main items
// are those of the PRs want, and returns them by PR number.
func (f *fh) waitConflictItems(c *http.Client, want ...int) map[int]map[string]any {
	f.t.Helper()
	return waitItems(f, c, "conflict", func(it map[string]any) int {
		return int(it["pr"].(map[string]any)["number"].(float64))
	}, want)
}

// waitFixing waits until the snapshot says the Agent is fixing the PRs
// want, and no others.
func (f *fh) waitFixing(c *http.Client, want ...int) {
	f.t.Helper()
	var got []int
	for deadline := time.Now().Add(waitBudget); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) { //nolint:forbidigo // polls inside a deadline loop
		got = []int{}
		for _, x := range objects(f.t, f.state(c), "prFixing") {
			got = append(got, int(x["number"].(float64)))
		}
		if slices.Equal(got, want) {
			return
		}
	}
	f.t.Fatalf("the Agent fixes PRs %v, want %v", got, want)
}

// sessionByID is Session id in the snapshot; ok is false when fh has none.
func (f *fh) sessionByID(c *http.Client, id string) (map[string]any, bool) {
	f.t.Helper()
	for _, s := range objects(f.t, f.state(c), "sessions") {
		if s["id"] == id {
			return s, true
		}
	}
	return nil, false
}

// waitFirstTurn waits for Session id's first user turn and returns it.
func (f *fh) waitFirstTurn(c *http.Client, id string) string {
	f.t.Helper()
	for deadline := time.Now().Add(waitBudget); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) { //nolint:forbidigo // polls inside a deadline loop
		if got := userTexts(f.transcript(c, id)); len(got) > 0 {
			return got[0]
		}
	}
	f.t.Fatalf("Session %s never got a turn", id)
	return ""
}

func TestAConflictingTicketPRGetsConflictsWithMainInPlaceOfMerge(t *testing.T) {
	t.Parallel()
	f, c, repo := conflictFh(t, script{}, conflictPR())

	// No Session runs on the PR's branch: the item says which Agent a new
	// one starts with.
	it := f.waitConflictItems(c, 5)[5]
	if it["ticket"] != "11" || it["branch"] != "11-form" || it["starts"] != "Claude Code" {
		t.Errorf("item %v, want Ticket 11 on 11-form, starting Claude Code", it)
	}
	f.waitPRItems(c) // no Merge PR #5 item beside it
	if got := f.ticketPR(c, repo, "11")["merge"]; got != "dirty" {
		t.Errorf("the Ticket row's PR has merge %v, want dirty", got)
	}

	// Its checks passed, and still fh neither merges it nor updates its branch.
	if status, body := f.merge(c, repo, 5, greenHead); status != http.StatusConflict || body["reason"] != "conflicts" {
		t.Errorf("merge: status %d (%v), want 409 conflicts", status, body)
	}
	if status, body := f.updateBranch(c, repo, 5); status != http.StatusConflict || body["reason"] != "conflicts" {
		t.Errorf("update branch: status %d (%v), want 409 conflicts", status, body)
	}
}

func TestAConflictingPRWithoutPassedChecksGetsTheItemToo(t *testing.T) {
	t.Parallel()
	// GitHub starts no checks on a branch that conflicts.
	pr := conflictPR()
	pr["statusCheckRollup"] = []map[string]any{}
	f, c, _ := conflictFh(t, script{}, pr)
	f.waitConflictItems(c, 5)
}

func TestAskTheAgentToFixNeedsAnOpenConflictingPR(t *testing.T) {
	t.Parallel()
	f, c, repo := conflictFh(t, script{}, behindPR())
	if status, body := f.askFix(c, repo, 5); status != http.StatusConflict || body["reason"] != "no-conflict" {
		t.Errorf("a PR that is only behind: status %d (%v), want 409 no-conflict", status, body)
	}
	if status, _ := f.askFix(c, repo, 99); status != http.StatusNotFound {
		t.Errorf("no such PR: status %d, want 404", status)
	}
	if n := len(objects(t, f.state(c), "sessions")); n != 0 {
		t.Errorf("%d Sessions, want none started", n)
	}
}

func TestAskTheAgentToFixQueuesTheRebaseInThePRsLiveSession(t *testing.T) {
	t.Parallel()
	// The Session's turn holds until the message is queued (#220).
	gate, openGate := turnGate(t)
	f, c, repo := conflictFh(t, script{
		"prompts": map[string]any{"work": []any{map[string]any{"waitFile": gate}}},
		"default": []any{map[string]any{"say": "rebased"}},
	}, conflictPR())
	tab := f.connectTab(c)
	id := f.startSession(c, map[string]any{"project": repo, "branch": "11-form", "agent": "claude", "prompt": "work"})
	waitState(t, tab, id, "working")
	f.waitPRItemWhere(c, 5, func(it map[string]any) bool {
		return it["kind"] == "conflict" && it["session"] == id && it["starts"] == nil
	})

	status, body := f.askFix(c, repo, 5)
	if status != http.StatusAccepted || body["session"] != id || body["started"] != false {
		t.Fatalf("ask: status %d (%v), want 202 for Session %s, none started", status, body, id)
	}
	if q := f.sessionDetail(c, id)["queued"]; q != rebasePrompt {
		t.Errorf("queued = %v, want the rebase turn", q)
	}
	// The item goes while the Agent works, and a second ask is refused.
	f.waitFixing(c, 5)
	f.waitConflictItems(c)
	if status, body := f.askFix(c, repo, 5); status != http.StatusConflict || body["reason"] != "fixing" {
		t.Errorf("a second ask: status %d (%v), want 409 fixing", status, body)
	}

	openGate()
	// The rebase runs as the Session's next turn. It ends with the PR still
	// conflicting, so the item is back.
	f.waitConflictItems(c, 5)
	f.waitFixing(c)
	if got := userTexts(f.transcript(c, id)); !slices.Equal(got, []string{"work", rebasePrompt}) {
		t.Errorf("user turns %v, want work, then the rebase", got)
	}
	if n := len(objects(t, f.state(c), "sessions")); n != 1 {
		t.Errorf("%d Sessions, want the PR's one", n)
	}
}

func TestAskTheAgentToFixReplacesAnExitedSessionInTheSameWorktree(t *testing.T) {
	t.Parallel()
	f, c, repo := conflictFh(t, script{
		"prompts": map[string]any{"work": []any{map[string]any{"exit": 3}}},
		"default": []any{map[string]any{"say": "rebased"}},
	}, conflictPR())
	tab := f.connectTab(c)
	old := f.startSession(c, map[string]any{"project": repo, "branch": "11-form", "agent": "claude", "prompt": "work"})
	was := waitState(t, tab, old, "exited")
	f.waitPRItemWhere(c, 5, func(it map[string]any) bool { return it["kind"] == "conflict" && it["starts"] == "Claude Code" })

	status, body := f.askFix(c, repo, 5)
	if status != http.StatusAccepted || body["started"] != true {
		t.Fatalf("ask: status %d (%v), want 202 with a Session started", status, body)
	}
	id, _ := body["session"].(string)
	if id == "" || id == old {
		t.Fatalf("Session %q, want a new one", id)
	}
	if got := f.waitFirstTurn(c, id); got != rebasePrompt {
		t.Errorf("the new Session's first turn is %q, want the rebase", got)
	}
	fresh, _ := f.sessionByID(c, id)
	if fresh["worktree"] != was["worktree"] || fresh["agent"] != "claude" {
		t.Errorf("new Session %v, want claude in the Worktree %v", fresh, was["worktree"])
	}
	if fresh["link"] == nil {
		t.Errorf("new Session %v, want it linked to Ticket 11", fresh)
	}
	// The Worktree keeps one Session: fh closed the exited one.
	if _, ok := f.sessionByID(c, old); ok {
		t.Errorf("the exited Session %s is still there, want it closed", old)
	}
}

func TestAskTheAgentToFixMakesAWorktreeOnThePRsBranch(t *testing.T) {
	t.Parallel()
	f, c, repo := conflictFh(t, script{"default": []any{map[string]any{"say": "rebased"}}}, conflictPR())
	f.waitConflictItems(c, 5)

	status, body := f.askFix(c, repo, 5)
	if status != http.StatusAccepted || body["started"] != true {
		t.Fatalf("ask: status %d (%v), want 202 with a Session started", status, body)
	}
	id := body["session"].(string)
	if got := f.waitFirstTurn(c, id); got != rebasePrompt {
		t.Errorf("the new Session's first turn is %q, want the rebase", got)
	}
	s, _ := f.sessionByID(c, id)
	if s["worktree"] == repo {
		t.Fatalf("the new Session runs in the main tree, want a Worktree of its own")
	}
	var branch any
	for _, p := range objects(t, f.state(c), "projects") {
		for _, w := range objects(t, p, "worktrees") {
			if w["path"] == s["worktree"] {
				branch = w["branch"]
			}
		}
	}
	if branch != "11-form" {
		t.Errorf("the new Session's Worktree %v is on %v, want the PR's branch 11-form", s["worktree"], branch)
	}
}

func TestTheButtonStaysAwayWhileGitHubDoesNotKnowThePRsMergeStateMidFix(t *testing.T) {
	t.Parallel()
	gate, openGate := turnGate(t)
	f, c, repo, g := conflictFhWithGh(t, script{
		"prompts": map[string]any{rebasePrompt: []any{map[string]any{"waitFile": gate}}},
	}, conflictPR())
	f.waitConflictItems(c, 5)
	if status, body := f.askFix(c, repo, 5); status != http.StatusAccepted {
		t.Fatalf("ask: status %d (%v)", status, body)
	}
	f.waitFixing(c, 5)

	// The Agent pushed: GitHub says UNKNOWN for a moment. The PR is then
	// neither in conflict nor being fixed, as far as fh can tell.
	unknown := conflictPR()
	unknown["mergeStateStatus"] = "UNKNOWN"
	g.setPRs([]map[string]any{unknown})
	boardRefresh(t, f, c, repo)
	f.waitFixing(c)

	// It conflicts again while the same turn still runs: fh still knows
	// the Agent works on it, so no item and no second turn.
	g.setPRs([]map[string]any{conflictPR()})
	boardRefresh(t, f, c, repo)
	f.waitFixing(c, 5)
	f.waitConflictItems(c)
	if status, body := f.askFix(c, repo, 5); status != http.StatusConflict || body["reason"] != "fixing" {
		t.Errorf("a second ask: status %d (%v), want 409 fixing", status, body)
	}
	openGate()
	f.waitConflictItems(c, 5)
}

// heldFh is conflictFh, with the PR's branch 11-form checked out in a
// Worktree fh didn't create, made before fh reads the Project (#645).
func heldFh(t *testing.T, s script) (f *fh, c *http.Client, repo, held string) {
	t.Helper()
	repo = githubRepo(t)
	tmp, err := filepath.EvalSymlinks(t.TempDir()) // git reports /private/var on macOS
	if err != nil {
		t.Fatal(err)
	}
	held = filepath.Join(tmp, "other-name")
	git(t, repo, "worktree", "add", "-b", "11-form", held)
	newFakeGh(t, mergeIssues, []map[string]any{conflictPR()}, true)
	f = startFhWithAgent(t, s)
	c = f.authorisedClient()
	f.addProject(c, repo)
	return f, c, repo, held
}

func TestAskTheAgentToFixNamesTheWorktreeFhDidNotCreateThatHoldsTheBranch(t *testing.T) {
	t.Parallel()
	f, c, repo, held := heldFh(t, script{})
	f.waitConflictItems(c, 5)

	status, body := f.askFix(c, repo, 5)
	if status != http.StatusConflict || body["reason"] != "agent-worktree" || body["worktree"] != held {
		t.Errorf("ask: status %d (%v), want 409 agent-worktree naming %s", status, body, held)
	}
	if n := len(objects(t, f.state(c), "sessions")); n != 0 {
		t.Errorf("%d Sessions, want none started", n)
	}
	f.waitFixing(c) // nothing counts as being fixed
}

func TestAskTheAgentToFixInTheWorktreeThatHoldsTheBranchStartsTheSessionThere(t *testing.T) {
	t.Parallel()
	f, c, repo, held := heldFh(t, script{"default": []any{map[string]any{"say": "rebased"}}})
	f.waitConflictItems(c, 5)
	// Another Worktree than the one that holds the branch is refused.
	if status, body := f.post(c, "/api/prs/fix-conflicts", map[string]any{"project": repo, "number": 5, "worktree": repo}); status != http.StatusConflict || body["reason"] != "agent-worktree" {
		t.Errorf("ask in the main tree: status %d (%v), want 409 agent-worktree", status, body)
	}

	status, body := f.post(c, "/api/prs/fix-conflicts", map[string]any{"project": repo, "number": 5, "worktree": held})
	if status != http.StatusAccepted || body["started"] != true {
		t.Fatalf("ask in %s: status %d (%v), want 202 with a Session started", held, status, body)
	}
	id := body["session"].(string)
	if got := f.waitFirstTurn(c, id); got != rebasePrompt {
		t.Errorf("the Session's first turn is %q, want the rebase", got)
	}
	if s, _ := f.sessionByID(c, id); s["worktree"] != held {
		t.Errorf("the Session runs in %v, want %s", s["worktree"], held)
	}

}

func TestTheConflictItemNamesTheWorktreeFhDidNotCreateThatHoldsTheBranch(t *testing.T) {
	t.Parallel()
	f, c, _, held := heldFh(t, script{})
	it := f.waitConflictItems(c, 5)[5]
	if it["held"] != held || it["starts"] != nil {
		t.Errorf("item %v, want held %s and nothing it starts on its own", it, held)
	}
}
