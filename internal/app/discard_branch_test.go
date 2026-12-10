package app_test

import (
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"testing"
	"time"
)

// Discard branch, the second button of the "#N has a branch but no
// Session" Inbox item (#565, ADR-0017): a first POST without confirm lists
// the commits that would be lost; the confirmed POST, with the head the
// dialog showed, removes the Branch's Worktree and deletes the local
// branch. The branch on GitHub (here the bare origin) stays.

// discard posts Discard branch for Ticket ticket of feature on branch:
// without confirm it asks what would be lost; with it, head is the head
// the dialog listed.
func (f *fh) discard(c *http.Client, repo, feature, ticket, branch, head string, confirm bool) (int, map[string]any) {
	f.t.Helper()
	return f.post(c, "/api/branches/discard", map[string]any{"project": repo, "feature": feature, "ticket": ticket,
		"branch": branch, "head": head, "confirm": confirm})
}

// hasRef reports whether the git repo at dir has ref.
func hasRef(dir, ref string) bool {
	cmd := exec.Command("git", "rev-parse", "--verify", "-q", ref)
	cmd.Dir = dir
	return cmd.Run() == nil
}

// discardRepo is a Project with a GitHub origin (a local bare repo) and
// Spec #10 outside Now. Ticket #11's branch 11-form is in a Worktree fh
// made, two commits ahead of origin/main and pushed to origin, with no
// Session: the Inbox has its item. It returns the repo and the Worktree.
func discardRepo(t *testing.T, f *fh, c *http.Client) (repo, wt string, setPRs func([]map[string]any)) {
	t.Helper()
	repo = githubOriginRepo(t)
	_, _, setPRs = fakeGhLogged(t, outsideNow, nil, true)
	f.addProject(c, repo)
	wt = fhWorktree(t, f, c, repo, "11-form")
	twoCommits(t, wt)
	git(t, wt, "push", "-q", bareOrigin(repo), "11-form")
	if status, body := f.post(c, "/api/projects/refresh", nil); status != http.StatusNoContent {
		t.Fatalf("refresh: status %d (%v)", status, body)
	}
	f.waitNoSessionItems(c, "11")
	return repo, wt, setPRs
}

// commitsOf are the subjects of a Discard answer's commits, newest first.
func commitsOf(t *testing.T, body map[string]any) []string {
	t.Helper()
	var out []string
	for _, c := range objects(t, body, "commits") {
		if sha, _ := c["sha"].(string); len(sha) < 7 {
			t.Errorf("commit %v, want a short SHA", c)
		}
		s, _ := c["subject"].(string)
		out = append(out, s)
	}
	return out
}

func TestDiscardBranchListsTheCommitsThenRemovesTheWorktreeAndTheLocalBranch(t *testing.T) {
	t.Parallel()
	f := startAutopilotFh(t, script{"default": []any{map[string]any{"say": "ok"}}}, "done")
	c := f.authorisedClient()
	repo, wt, _ := discardRepo(t, f, c)

	status, body := f.discard(c, repo, "10", "11", "11-form", "", false)
	if status != http.StatusOK {
		t.Fatalf("discard without confirm: status %d (%v), want 200", status, body)
	}
	if got := commitsOf(t, body); len(got) != 2 || got[0] != "add form-test.txt" || got[1] != "add form.txt" {
		t.Errorf("commits %v, want the branch's two, newest first", got)
	}
	head, _ := body["head"].(string)
	if head != git(t, repo, "rev-parse", "11-form") {
		t.Errorf("head %q, want 11-form's", head)
	}
	if body["worktree"] != wt {
		t.Errorf("worktree %v, want %s", body["worktree"], wt)
	}
	// Asking changes nothing.
	if !hasRef(repo, "refs/heads/11-form") {
		t.Fatal("the local branch is gone after the question alone")
	}

	if status, body := f.discard(c, repo, "10", "11", "11-form", head, true); status != http.StatusNoContent {
		t.Fatalf("discard: status %d (%v), want 204", status, body)
	}
	if _, err := os.Stat(wt); !os.IsNotExist(err) {
		t.Errorf("Worktree %s still there (%v)", wt, err)
	}
	if hasRef(repo, "refs/heads/11-form") {
		t.Error("local branch 11-form still there")
	}
	if !hasRef(bareOrigin(repo), "refs/heads/11-form") {
		t.Error("the branch on origin is gone, want it kept")
	}

	// The Ticket is Startable again, and the item is gone.
	f.waitNoSessionItems(c)
	if tk := ticketByNumber(t, featureByID(t, f.board(c, repo), "10"), "11"); tk["startable"] != true {
		t.Errorf("Ticket #11 %v, want Startable", tk)
	}
}

// Discard removes the Worktree as Remove Worktree does: an Exited Session
// in it, which leaves the branch with no Session, is named in the dialog
// and closed in the same step. A confirm that doesn't name it changes
// nothing and asks again.
func TestDiscardBranchClosesTheExitedSessionTheDialogNamed(t *testing.T) {
	t.Parallel()
	f := startAutopilotFh(t, script{"default": []any{map[string]any{"exit": 2}}}, "done")
	c := f.authorisedClient()
	repo, wt, _ := discardRepo(t, f, c)
	tab := f.connectTab(c)
	id := f.startSession(c, map[string]any{"project": repo, "worktree": wt, "agent": "claude"})
	waitState(t, tab, id, "idle")
	f.post(c, "/api/sessions/"+id+"/prompt", map[string]string{"text": "crash"})
	waitState(t, tab, id, "exited")
	f.waitNoSessionItems(c, "11")

	status, body := f.discard(c, repo, "10", "11", "11-form", "", false)
	if status != http.StatusOK {
		t.Fatalf("discard without confirm: status %d (%v), want 200", status, body)
	}
	if s := objects(t, body, "sessions"); len(s) != 1 || s[0]["id"] != id || s[0]["state"] != "exited" {
		t.Fatalf("sessions %v, want the Exited Session %s", body["sessions"], id)
	}
	head, _ := body["head"].(string)

	status, body = f.post(c, "/api/branches/discard", map[string]any{"project": repo, "feature": "10", "ticket": "11",
		"branch": "11-form", "head": head, "confirm": true, "sessions": []string{}})
	if status != http.StatusConflict || body["reason"] != "sessions" {
		t.Errorf("confirm naming no Session: status %d (%v), want 409 sessions", status, body)
	}
	if _, err := os.Stat(wt); err != nil {
		t.Fatalf("Worktree: %v, want it kept after the refused confirm", err)
	}

	status, body = f.post(c, "/api/branches/discard", map[string]any{"project": repo, "feature": "10", "ticket": "11",
		"branch": "11-form", "head": head, "confirm": true, "sessions": []string{id}})

	if status != http.StatusNoContent {
		t.Fatalf("discard: status %d (%v), want 204", status, body)
	}
	if _, err := os.Stat(wt); !os.IsNotExist(err) {
		t.Errorf("Worktree %s still there (%v)", wt, err)
	}
	if hasRef(repo, "refs/heads/11-form") {
		t.Error("local branch 11-form still there")
	}
	if ids := sessionIDs(t, f, c); slices.Contains(ids, id) {
		t.Errorf("Session %s still listed, want it closed", id)
	}
}

// A commit that lands on the branch while Discard works, after its check
// of the head, stops it before the Worktree goes: the branch is never
// left without its Worktree (#565 review).
func TestDiscardBranchLeavesTheWorktreeWhenTheBranchMovesDuringTheDiscard(t *testing.T) {
	t.Parallel()
	var wt string
	opts := autopilotOptions(t, t.TempDir(), script{"default": []any{map[string]any{"say": "ok"}}}, verdicts(t, "done"))
	opts.BeforeWorktreeRemove = func() { commitFile(t, wt, "late.txt", "one more\n") }
	f := startFhWith(t, opts)
	c := f.authorisedClient()
	repo, path, _ := discardRepo(t, f, c)
	wt = path
	_, body := f.discard(c, repo, "10", "11", "11-form", "", false)
	shown, _ := body["head"].(string)

	status, body := f.discard(c, repo, "10", "11", "11-form", shown, true)

	if status != http.StatusConflict || body["reason"] != "moved" {
		t.Errorf("discard: status %d (%v), want 409 moved", status, body)
	}
	if _, err := os.Stat(filepath.Join(wt, "late.txt")); err != nil {
		t.Errorf("Worktree: %v, want it kept", err)
	}
	if !hasRef(repo, "refs/heads/11-form") {
		t.Error("the local branch is gone")
	}
}

// Discard refuses, with its reason, and changes nothing: when an open PR
// uses the branch, when the Worktree has uncommitted files, when the
// branch is checked out in the main tree, and in an Agent worktree.
func TestDiscardBranchRefusesAndChangesNothing(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		reason string
		// setup makes the case and returns the branch's folder, which must
		// stay.
		setup func(t *testing.T, f *fh, c *http.Client) (repo, dir string)
	}{
		"an open PR uses the branch": {"open-pr", func(t *testing.T, f *fh, c *http.Client) (string, string) {
			repo, wt, setPRs := discardRepo(t, f, c)
			setPRs([]map[string]any{ghPR(5, "11-form", "OPEN")})
			return repo, wt
		}},
		"the Worktree has uncommitted files": {"uncommitted", func(t *testing.T, f *fh, c *http.Client) (string, string) {
			repo, wt, _ := discardRepo(t, f, c)
			writeFile(t, filepath.Join(wt, "notes.txt"), "not committed\n")
			return repo, wt
		}},
		"the Worktree is locked": {"locked", func(t *testing.T, f *fh, c *http.Client) (string, string) {
			repo, wt, _ := discardRepo(t, f, c)
			git(t, repo, "worktree", "lock", wt)
			f.post(c, "/api/projects/refresh", nil)
			return repo, wt
		}},
		"the branch is in the main tree": {"main-tree", func(t *testing.T, f *fh, c *http.Client) (string, string) {
			repo := githubOriginRepo(t)
			git(t, repo, "checkout", "-q", "-b", "11-form", "origin/main")
			twoCommits(t, repo)
			fakeGh(t, outsideNow, nil, true)
			f.addProject(c, repo)
			f.waitNoSessionItems(c, "11")
			return repo, repo
		}},
		"the branch is in an Agent worktree": {"agent-worktree", func(t *testing.T, f *fh, c *http.Client) (string, string) {
			repo := githubOriginRepo(t)
			agentWt := filepath.Join(realPath(t, t.TempDir()), "agent-11")
			git(t, repo, "worktree", "add", "-q", "-b", "11-form", agentWt, "origin/main")
			twoCommits(t, agentWt)
			fakeGh(t, outsideNow, nil, true)
			f.addProject(c, repo)
			f.waitNoSessionItems(c, "11")
			return repo, agentWt
		}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := startAutopilotFh(t, script{"default": []any{map[string]any{"say": "ok"}}}, "done")
			c := f.authorisedClient()
			repo, dir := tc.setup(t, f, c)
			head := git(t, repo, "rev-parse", "11-form")

			for _, confirm := range []bool{false, true} {
				status, body := f.discard(c, repo, "10", "11", "11-form", head, confirm)
				if status != http.StatusConflict || body["reason"] != tc.reason {
					t.Errorf("discard (confirm %v): status %d (%v), want 409 %s", confirm, status, body, tc.reason)
				}
				if msg, _ := body["error"].(string); msg == "" {
					t.Errorf("discard (confirm %v): %v, want a message that says why", confirm, body)
				}
			}
			if got := git(t, repo, "rev-parse", "11-form"); got != head {
				t.Errorf("11-form at %s, want it still at %s", got, head)
			}
			if _, err := os.Stat(dir); err != nil {
				t.Errorf("%s: %v, want it kept", dir, err)
			}
		})
	}
}

// The item says why it can't be discarded, so the UI shows the reason in
// place of the button: here for uncommitted files in the Worktree.
func TestTheNoSessionItemSaysWhyItCantBeDiscarded(t *testing.T) {
	t.Parallel()
	f := startAutopilotFh(t, script{"default": []any{map[string]any{"say": "ok"}}}, "done")
	c := f.authorisedClient()
	_, wt, _ := discardRepo(t, f, c)
	if item := f.waitNoSessionItems(c, "11")["11"]; item["noDiscard"] != nil {
		t.Fatalf("item %v, want it discardable", item)
	}
	writeFile(t, filepath.Join(wt, "notes.txt"), "not committed\n")
	if status, body := f.post(c, "/api/projects/refresh", nil); status != http.StatusNoContent {
		t.Fatalf("refresh: status %d (%v)", status, body)
	}

	var item map[string]any
	for deadline := time.Now().Add(waitBudget); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) { //nolint:forbidigo // polls inside a deadline loop
		item = f.waitNoSessionItems(c, "11")["11"]
		why, _ := item["noDiscard"].(map[string]any)
		if why["reason"] == "uncommitted" && why["message"] != "" {
			return
		}
	}
	t.Fatalf("item %v, want it to say it can't be discarded for the uncommitted files", item)
}

// A commit added to the branch after the dialog listed the commits is not
// lost unseen: the confirm carries the head the dialog showed, and fh
// refuses with the new list when the branch moved since.
func TestDiscardBranchRefusesWhenTheBranchMovedSinceTheDialog(t *testing.T) {
	t.Parallel()
	f := startAutopilotFh(t, script{"default": []any{map[string]any{"say": "ok"}}}, "done")
	c := f.authorisedClient()
	repo, wt, _ := discardRepo(t, f, c)
	_, body := f.discard(c, repo, "10", "11", "11-form", "", false)
	shown, _ := body["head"].(string)

	commitFile(t, wt, "late.txt", "one more\n")

	status, body := f.discard(c, repo, "10", "11", "11-form", shown, true)
	if status != http.StatusConflict || body["reason"] != "moved" {
		t.Fatalf("discard: status %d (%v), want 409 moved", status, body)
	}
	if got := commitsOf(t, body); len(got) != 3 || got[0] != "add late.txt" {
		t.Errorf("commits %v, want the new list with add late.txt first", got)
	}
	if body["head"] != git(t, repo, "rev-parse", "11-form") {
		t.Errorf("head %v, want the new head", body["head"])
	}
	if !hasRef(repo, "refs/heads/11-form") {
		t.Error("the local branch is gone")
	}
	if _, err := os.Stat(filepath.Join(wt, "late.txt")); err != nil {
		t.Errorf("Worktree: %v, want it kept", err)
	}
}
