package app_test

import (
	"net/http"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// One rule for a merged branch (#558, ADR-0017): a branch is merged when its
// PR is Merged and the branch's head is the PR's head commit, or when
// origin/main has its commits (by ancestry, `git cherry` or one squash
// commit). The Board's Stage, the Remove Worktree check and Autopilot's
// Startable all read it. fh doesn't fetch here; the tests fetch from the
// local bare origin themselves, as `git fetch` would.

// mergedBranchIssues: Spec #10 in Now, its one Ticket #11 ready for an Agent.
var mergedBranchIssues = []ghIssue{
	{Number: 10, Title: "Login", State: "OPEN", Labels: []string{"roadmap:now", "ready-for-agent"}, SubIssues: []int{11}},
	{Number: 11, Title: "Form", State: "OPEN", Labels: []string{"ready-for-agent"}, Parent: 10},
}

// branchCase is one state of Ticket #11's branch 11-form. work commits on
// the branch in dir (the Worktree or the main tree, checked out on it) and
// returns the PRs gh lists.
type branchCase struct {
	name   string
	merged bool
	// mergedPR: a PR of the Ticket is Merged and nothing came after it, so
	// the open Ticket is not Startable (#442). A branch merged without a PR
	// leaves it Startable.
	mergedPR bool
	work     func(t *testing.T, repo, dir string) []map[string]any
}

// originMain is a second clone of repo's bare origin, for changing main
// the way GitHub does when it merges.
func originMain(t *testing.T, repo string) string {
	t.Helper()
	other := filepath.Join(t.TempDir(), "github")
	git(t, filepath.Dir(repo), "clone", "-q", bareOrigin(repo), other)
	commitFile(t, other, "elsewhere.txt", "main moved on\n")
	return other
}

func bareOrigin(repo string) string { return filepath.Join(filepath.Dir(repo), "origin.git") }

// pushAndFetch pushes other's main to the bare origin and updates repo's
// origin/main from it, as a `git fetch` by the user would.
func pushAndFetch(t *testing.T, repo, other string) {
	t.Helper()
	git(t, other, "push", "-q", "origin", "main")
	git(t, repo, "fetch", "-q", bareOrigin(repo), "+main:refs/remotes/origin/main")
}

// twoCommits puts two commits on the branch checked out in dir.
func twoCommits(t *testing.T, dir string) {
	t.Helper()
	commitFile(t, dir, "form.txt", "1\n")
	commitFile(t, dir, "form-test.txt", "2\n")
}

// mergedPRAt is PR #5 of 11-form, Merged at head.
func mergedPRAt(head string) []map[string]any {
	pr := ghPR(5, "11-form", "MERGED")
	pr["headRefOid"] = head
	return []map[string]any{pr}
}

var branchCases = []branchCase{
	{name: "squash merged into origin/main", merged: true, work: func(t *testing.T, repo, dir string) []map[string]any {
		twoCommits(t, dir)
		other := originMain(t, repo)
		git(t, other, "fetch", "-q", dir, "11-form")
		git(t, other, "merge", "-q", "--squash", "FETCH_HEAD")
		git(t, other, "commit", "-q", "-m", "Form (#5)")
		pushAndFetch(t, repo, other)
		return nil
	}},
	{name: "rebase merged into origin/main", merged: true, work: func(t *testing.T, repo, dir string) []map[string]any {
		twoCommits(t, dir)
		other := originMain(t, repo)
		git(t, other, "fetch", "-q", dir, "11-form")
		git(t, other, "cherry-pick", "origin/main..FETCH_HEAD")
		pushAndFetch(t, repo, other)
		return nil
	}},
	{name: "PR merged at the branch's head", merged: true, mergedPR: true, work: func(t *testing.T, repo, dir string) []map[string]any {
		twoCommits(t, dir)
		return mergedPRAt(git(t, dir, "rev-parse", "HEAD"))
	}},
	{name: "PR merged, then one more local commit", merged: false, work: func(t *testing.T, repo, dir string) []map[string]any {
		twoCommits(t, dir)
		prs := mergedPRAt(git(t, dir, "rev-parse", "HEAD"))
		commitFile(t, dir, "later.txt", "not in the PR\n")
		return prs
	}},
	{name: "ahead with no PR", merged: false, work: func(t *testing.T, repo, dir string) []map[string]any {
		twoCommits(t, dir)
		return nil
	}},
}

// waitWorktreePRRead waits until the Worktree at path shows the answer gh
// now gives: its PR when withPR, else none. Any answer isn't enough: the
// fetch from adding the Project says "no PR", and the Worktree shows that
// until the background fetch that the board refresh starts has landed (#743).
func waitWorktreePRRead(t *testing.T, f *fh, c *http.Client, path string, withPR bool) map[string]any {
	t.Helper()
	for deadline := time.Now().Add(waitBudget); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) { //nolint:forbidigo // polls inside a deadline loop
		w := worktreeAt(t, projects(t, f.state(c))[0], path)
		if (withPR && w["pr"] != nil) || (!withPR && w["noPR"] == true) {
			return w
		}
	}
	t.Fatalf("the Worktree at %s never showed gh's PRs (want a PR: %v)", path, withPR)
	return nil
}

func TestTheBoardAndRemoveWorktreeReadAMergedBranchTheSame(t *testing.T) {
	t.Parallel()
	for _, bc := range branchCases {
		t.Run(bc.name, func(t *testing.T) {
			t.Parallel()
			f := startFhWithAgent(t, script{})
			c := f.authorisedClient()
			repo := githubOriginRepo(t)
			g := newFakeGh(t, mergedBranchIssues, nil, true)
			f.addProject(c, repo)
			wt := fhWorktree(t, f, c, repo, "11-form")
			prs := bc.work(t, repo, wt)
			if prs != nil {
				g.setPRs(prs)
			}

			board := boardRefresh(t, f, c, repo) // reads the PRs past gh's cache
			f.post(c, "/api/projects/refresh", nil)
			w := waitWorktreePRRead(t, f, c, wt, prs != nil)
			tk := ticketByNumber(t, featureByID(t, board, "10"), "11")

			wantStage, wantRemoval := "implementing", "its branch isn't merged into origin/main"
			if bc.merged {
				wantStage, wantRemoval = "tickets", ""
			}
			if tk["stage"] != wantStage {
				t.Errorf("Ticket #11 at %v, want %s", tk["stage"], wantStage)
			}
			if want := bc.merged && !bc.mergedPR; tk["startable"] != want {
				t.Errorf("Ticket #11 startable %v, want %v", tk["startable"], want)
			}
			if w["removal"] != wantRemoval {
				t.Errorf("removal %q, want %q", w["removal"], wantRemoval)
			}
		})
	}
}

// The one Autopilot decision #558 changed (ADR-0017): a Ticket whose only
// branch is merged is no longer at Implementing, so Autopilot starts it
// like any Startable ticket. A branch that isn't merged still holds the
// Ticket at Implementing; it is a Branch with no Session, which Autopilot
// resumes in a Worktree on it (#563). Autopilot starts nothing on a Ticket
// whose PR is merged: TestAutopilotSkipsAnOpenTicketWhosePRIsMerged (#442).
func TestAutopilotStartsATicketWhoseLeftoverBranchIsMergedAndResumesOneThatIsAhead(t *testing.T) {
	t.Parallel()
	for _, bc := range branchCases {
		if bc.mergedPR {
			continue
		}
		t.Run(bc.name, func(t *testing.T) {
			t.Parallel()
			f := startAutopilotFh(t, script{"default": []any{map[string]any{"say": "ok"}}}, "asking")
			c := f.authorisedClient()
			repo := githubOriginRepo(t)
			// The leftover branch: no Worktree, no Session.
			git(t, repo, "checkout", "-q", "-b", "11-form", "origin/main")
			prs := bc.work(t, repo, repo)
			git(t, repo, "checkout", "-q", "main")
			fakeGh(t, mergedBranchIssues, prs, true)
			f.addProject(c, repo)

			tk := ticketByNumber(t, featureByID(t, boardRefresh(t, f, c, repo), "10"), "11")
			if tk["startable"] != bc.merged {
				t.Fatalf("Ticket #11 at %v, startable %v; want startable %v", tk["stage"], tk["startable"], bc.merged)
			}
			f.setAutopilot(c, repo, true)
			s := f.waitAutopilotSessions(c, 1)[0]
			if wt, _ := s["worktree"].(string); !strings.HasSuffix(wt, "11-form") {
				t.Errorf("worktree %q, want one on the Ticket's branch", wt)
			}
			id, _ := s["id"].(string)
			f.waitTurnEnded(c, id)
			got := userTexts(f.transcript(c, id))
			if len(got) != 1 || firstLine(got[0]) != "/implement #11" {
				t.Fatalf("prompt %v, want the implement skill on #11", got)
			}
			if resumed := strings.Contains(got[0], continueNote); resumed == bc.merged {
				t.Errorf("prompt %q says %q: %v, want %v", got[0], continueNote, resumed, !bc.merged)
			}
		})
	}
}

// Without a remote, the base is the local main and nothing is fetched: a
// branch squash merged into main is not ahead, one with its own commits is.
func TestWithoutARemoteASquashMergedBranchIsNotAhead(t *testing.T) {
	t.Parallel()
	for _, squash := range []bool{true, false} {
		t.Run(map[bool]string{true: "squash merged", false: "ahead"}[squash], func(t *testing.T) {
			t.Parallel()
			f := startFh(t, t.TempDir())
			c := f.authorisedClient()
			repo := realPath(t, newRepo(t, t.TempDir(), "shop"))
			scratch(t, repo, "login/spec.md", nowSpec("Login"))
			scratch(t, repo, "login/issues/01-form.md", ticket("01", "Login form", "ready-for-agent", "None"))
			git(t, repo, "checkout", "-q", "-b", "01-form")
			twoCommits(t, repo)
			git(t, repo, "checkout", "-q", "main")
			commitFile(t, repo, "other.txt", "main moved on\n")
			if squash {
				git(t, repo, "merge", "-q", "--squash", "01-form")
				git(t, repo, "commit", "-q", "-m", "Login form")
			}
			f.addProject(c, repo)

			tk := ticketByNumber(t, featureByID(t, boardRefresh(t, f, c, repo), "login"), "01")
			want := map[bool]string{true: "tickets", false: "implementing"}[squash]
			if tk["stage"] != want {
				t.Errorf("Ticket 01 at %v, want %s", tk["stage"], want)
			}
		})
	}
}
