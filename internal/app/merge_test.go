package app_test

import (
	"encoding/json"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"
)

// Merge a PR from the Ticket row and the Worktree panel (#290, ADR-0016):
// fh merges an Open, non-Draft PR whose checks passed, with the first
// method the repo allows, only at the head commit it read.

// mergeIssues are Spec #10 with Ticket #11, whose PR is #5.
var mergeIssues = []ghIssue{
	{Number: 10, Title: "Login", State: "OPEN", Labels: []string{"ready-for-agent"}, SubIssues: []int{11}},
	{Number: 11, Title: "Form", State: "OPEN", Labels: []string{"ready-for-agent"}, Parent: 10},
}

// greenHead is the head commit of mergeablePR.
const greenHead = "c0ffee5"

// mergeablePR is PR #5 of Ticket #11: Open, not Draft, its one check
// passed, at greenHead.
func mergeablePR() map[string]any {
	pr := ghPR(5, "11-form", "OPEN", namedCheck("ubuntu", "COMPLETED", "SUCCESS"))
	pr["title"] = "Form"
	pr["headRefOid"] = greenHead
	return pr
}

// namedCheck is a GitHub Actions check with a name, as the Merge dialog
// lists it.
func namedCheck(name, status, conclusion string) map[string]any {
	c := checkRun(status, conclusion)
	c["name"] = name
	return c
}

// mergeFh serves mergeIssues and prs through a fake gh and adds the repo.
func mergeFh(t *testing.T, prs ...map[string]any) (*fh, *http.Client, string, ghFake) {
	t.Helper()
	repo := githubRepo(t)
	g := newFakeGh(t, mergeIssues, prs, true)
	f := startFh(t, t.TempDir())
	c := f.authorisedClient()
	f.addProject(c, repo)
	return f, c, repo, g
}

// merge merges PR n at head with squash, what the fake repo allows first
// unless a test changes it.
func (f *fh) merge(c *http.Client, project string, n int, head string) (int, map[string]any) {
	f.t.Helper()
	return f.mergeWith(c, project, n, head, "squash")
}

func (f *fh) mergeWith(c *http.Client, project string, n int, head, method string) (int, map[string]any) {
	f.t.Helper()
	return f.post(c, "/api/prs/merge", map[string]any{"project": project, "number": n, "head": head, "method": method})
}

// mergeView is what the Merge dialog shows for PR n, or why fh holds Merge
// back, with the status.
func (f *fh) mergeView(c *http.Client, project string, n int) (int, map[string]any) {
	f.t.Helper()
	resp, err := c.Get(f.origin() + "/api/prs/merge?project=" + url.QueryEscape(project) + "&number=" + strconv.Itoa(n))
	if err != nil {
		f.t.Fatal(err)
	}
	var out map[string]any
	if err := json.Unmarshal([]byte(readBody(f.t, resp)), &out); err != nil {
		f.t.Fatal(err)
	}
	return resp.StatusCode, out
}

func TestMergeTakesTheFirstMethodTheRepoAllowsAtTheHeadCommitItRead(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		squash, merge, rebase bool
		want                  string
	}{
		"all allowed":      {true, true, true, "--squash"},
		"no squash":        {false, true, true, "--merge"},
		"only rebase":      {false, false, true, "--rebase"},
		"squash or rebase": {true, false, true, "--squash"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f, c, repo, g := mergeFh(t, mergeablePR())
			g.setMergeMethods(tc.squash, tc.merge, tc.rebase)

			status, body := f.mergeWith(c, repo, 5, greenHead, strings.TrimPrefix(tc.want, "--"))

			if status != http.StatusOK {
				t.Fatalf("merge: status %d (%v)", status, body)
			}
			want := "pr merge 5 " + tc.want + " --match-head-commit " + greenHead
			if got := strings.TrimSpace(g.merges()); got != want {
				t.Errorf("gh ran %q, want %q", got, want)
			}
			if body["method"] != strings.TrimPrefix(tc.want, "--") {
				t.Errorf("answer %v, want method %s", body, tc.want)
			}
		})
	}
}

func TestMergeIsRefusedWithoutCallingGhForAPRThatDoesNotQualify(t *testing.T) {
	t.Parallel()
	with := func(change func(map[string]any)) map[string]any {
		pr := mergeablePR()
		change(pr)
		return pr
	}
	for name, pr := range map[string]map[string]any{
		"running check": with(func(p map[string]any) {
			p["statusCheckRollup"] = []map[string]any{namedCheck("ubuntu", "COMPLETED", "SUCCESS"), namedCheck("macos", "IN_PROGRESS", "")}
		}),
		"failed check": with(func(p map[string]any) {
			p["statusCheckRollup"] = []map[string]any{namedCheck("ubuntu", "COMPLETED", "FAILURE")}
		}),
		"no checks": with(func(p map[string]any) { p["statusCheckRollup"] = []map[string]any{} }),
		"Draft":     with(func(p map[string]any) { p["isDraft"] = true }),
		"merged":    with(func(p map[string]any) { p["state"] = "MERGED" }),
		"closed":    with(func(p map[string]any) { p["state"] = "CLOSED" }),
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f, c, repo, g := mergeFh(t, pr)

			status, body := f.merge(c, repo, 5, greenHead)

			if status != http.StatusConflict || body["error"] == "" {
				t.Errorf("merge: status %d (%v), want 409 with the reason", status, body)
			}
			if status, _ := f.mergeView(c, repo, 5); status != http.StatusConflict {
				t.Errorf("dialog: status %d, want 409, so no Merge button shows", status)
			}
			if m := g.merges(); m != "" {
				t.Errorf("gh ran %q, want no merge", m)
			}
		})
	}
}

func TestMergeReadsThePRAgainJustBeforeMerging(t *testing.T) {
	t.Parallel()
	f, c, repo, g := mergeFh(t, mergeablePR())
	if status, view := f.mergeView(c, repo, 5); status != http.StatusOK {
		t.Fatalf("dialog: status %d (%v), want the PR mergeable", status, view)
	}
	// A push after the dialog opened: new head, its check running.
	moved := mergeablePR()
	moved["headRefOid"] = "beef123"
	moved["statusCheckRollup"] = []map[string]any{namedCheck("ubuntu", "QUEUED", "")}
	g.setPRs([]map[string]any{moved})

	status, body := f.merge(c, repo, 5, greenHead)

	if status != http.StatusConflict || body["reason"] != "checks" {
		t.Errorf("merge: status %d (%v), want 409 for the running check", status, body)
	}
	// The new head passed, but the dialog showed the old one.
	moved["statusCheckRollup"] = []map[string]any{namedCheck("ubuntu", "COMPLETED", "SUCCESS")}
	g.setPRs([]map[string]any{moved})
	if status, body := f.merge(c, repo, 5, greenHead); status != http.StatusConflict || body["reason"] != "head" {
		t.Errorf("merge at the old head: status %d (%v), want 409", status, body)
	}
	if m := g.merges(); m != "" {
		t.Errorf("gh ran %q, want no merge", m)
	}
}

func TestMergeIsRefusedWhenTheRepoNoLongerAllowsTheMethodTheDialogNamed(t *testing.T) {
	t.Parallel()
	f, c, repo, g := mergeFh(t, mergeablePR())
	g.setMergeMethods(false, true, false) // squash turned off after the dialog read it

	status, body := f.mergeWith(c, repo, 5, greenHead, "squash")

	if status != http.StatusConflict || body["reason"] != "method" {
		t.Errorf("merge: status %d (%v), want 409 for the changed method", status, body)
	}
	if m := g.merges(); m != "" {
		t.Errorf("gh ran %q, want no merge", m)
	}
}

func TestTheMergeDialogNamesTheMethodTheChecksAndTheHead(t *testing.T) {
	t.Parallel()
	pr := mergeablePR()
	pr["statusCheckRollup"] = []map[string]any{namedCheck("ubuntu", "COMPLETED", "SUCCESS"), namedCheck("macos", "COMPLETED", "SKIPPED")}
	f, c, repo, g := mergeFh(t, pr)
	g.setMergeMethods(false, true, true)

	status, view := f.mergeView(c, repo, 5)

	if status != http.StatusOK {
		t.Fatalf("dialog: status %d (%v)", status, view)
	}
	want := map[string]any{"method": "merge", "allowed": []any{"merge", "rebase"}, "head": greenHead, "branch": "11-form", "title": "Form", "ticket": "11",
		"checks": []any{map[string]any{"name": "ubuntu", "result": "passed"}, map[string]any{"name": "macos", "result": "passed"}}}
	for k, v := range want {
		if asJSON(view[k]) != asJSON(v) {
			t.Errorf("%s = %v, want %v", k, view[k], v)
		}
	}
}

func TestAFailedMergeAnswersWithGhsOwnError(t *testing.T) {
	t.Parallel()
	f, c, repo, g := mergeFh(t, mergeablePR())
	const stderr = "GraphQL: Head branch was modified. Review and try the merge again. (mergePullRequest)"
	g.failMerges(stderr)

	status, body := f.merge(c, repo, 5, greenHead)

	if status != http.StatusBadGateway {
		t.Errorf("merge: status %d, want 502", status)
	}
	if msg := body["error"]; msg != stderr {
		t.Errorf("error %q, want gh's message unchanged: %q", msg, stderr)
	}
}

func TestAPRThatChangesAScreenIsNotMergedBeforeLooksGood(t *testing.T) {
	t.Parallel()
	f, c, repo, g := mergeFh(t, mergeablePR())
	g.setPRView(5, []string{"web/src/Board.tsx"}, "Adds the badge.")

	status, body := f.merge(c, repo, 5, greenHead)

	if status != http.StatusConflict || body["reason"] != "screenshot-review" {
		t.Errorf("merge: status %d (%v), want 409 until Looks good", status, body)
	}
	if status, view := f.mergeView(c, repo, 5); status != http.StatusConflict || view["reason"] != "screenshot-review" {
		t.Errorf("dialog: status %d (%v), want 409 with the Screenshot review reason", status, view)
	}
	if m := g.merges(); m != "" {
		t.Errorf("gh ran %q, want no merge", m)
	}
}

func TestAPRThatChangesAScreenMergesAfterLooksGood(t *testing.T) {
	t.Parallel()
	f, c, repo, g, s := reviewed(t, []string{"web/src/Board.tsx"}, "", nil)
	f.lastStop(c, repo)
	pr := mergeablePR()
	pr["headRefName"] = s["title"]
	g.setPRs([]map[string]any{pr})
	if status, body := f.post(c, "/api/autopilot/looks-good", map[string]any{"project": repo, "feature": "10", "ticket": "11"}); status != http.StatusNoContent {
		t.Fatalf("looks good: status %d (%v)", status, body)
	}

	status, body := f.merge(c, repo, 5, greenHead)

	if status != http.StatusOK {
		t.Fatalf("merge after Looks good: status %d (%v)", status, body)
	}
	if m := strings.TrimSpace(g.merges()); m != "pr merge 5 --squash --match-head-commit "+greenHead {
		t.Errorf("gh ran %q, want the merge", m)
	}
}

func TestAMergeStepsAutopilotAtOnce(t *testing.T) {
	t.Parallel()
	// #12 waits for #11, whose PR #5 was opened by hand: Autopilot has
	// nothing to start until the merge closes #11.
	issues := func(state string) []ghIssue {
		return []ghIssue{
			{Number: 10, Title: "Login", State: "OPEN", Labels: []string{"roadmap:now", "ready-for-agent"}, SubIssues: []int{11, 12}},
			{Number: 11, Title: "Form", State: state, Labels: []string{"ready-for-agent"}, Parent: 10},
			{Number: 12, Title: "Errors", State: "OPEN", Labels: []string{"ready-for-agent"}, Parent: 10, BlockedBy: map[int]string{11: state}},
		}
	}
	g := newFakeGh(t, issues("OPEN"), []map[string]any{mergeablePR()}, true)
	merged := mergeablePR()
	merged["state"] = "MERGED"
	g.afterMerge(issues("CLOSED"), []map[string]any{merged})
	// Autopilot's own look is an hour apart: a step now is the merge's.
	f := startSlowAutopilotFh(t, script{"default": []any{map[string]any{"say": "ok"}}}, "done")
	c := f.authorisedClient()
	repo := githubRepo(t)
	f.addProject(c, repo)
	reads := g.graphqlCalls()
	f.setAutopilot(c, repo, true)
	// Turning Autopilot on steps once; wait for its board read, so that
	// step sees #12 still blocked.
	for deadline := time.Now().Add(waitBudget); g.graphqlCalls() == reads; {
		if time.Now().After(deadline) {
			t.Fatal("turning Autopilot on never read the board")
		}
		time.Sleep(20 * time.Millisecond)
	}

	if status, body := f.merge(c, repo, 5, greenHead); status != http.StatusOK {
		t.Fatalf("merge: status %d (%v)", status, body)
	}

	s := f.waitAutopilotSessions(c, 1)[0]
	if link, _ := s["link"].(map[string]any); link["ticket"] != "12" {
		t.Errorf("Autopilot started %v, want #12, which the merge unblocked", s)
	}
}

// A Worktree whose PR GitHub merged at the Worktree's HEAD lost nothing,
// even before a fetch brings the merge in: "Close Session and remove
// Worktree" after a merge works at once (#290). One more commit on it
// keeps it.
func TestAWorktreeWhosePRWasMergedAtItsHeadIsRemovable(t *testing.T) {
	t.Parallel()
	f := startFhWithAgent(t, script{})
	c := f.authorisedClient()
	repo := githubRepo(t)
	g := newFakeGh(t, mergeIssues, nil, true)
	f.addProject(c, repo)
	wt := fhWorktree(t, f, c, repo, "11-form")
	commitFile(t, wt, "form.txt", "1\n")
	head := strings.TrimSpace(git(t, wt, "rev-parse", "HEAD"))
	pr := ghPR(5, "11-form", "MERGED")
	pr["headRefOid"] = head
	g.setPRs([]map[string]any{pr})

	removal := func() string {
		t.Helper()
		boardRefresh(t, f, c, repo) // reads the PRs past gh's cache
		f.post(c, "/api/projects/refresh", nil)
		for deadline := time.Now().Add(waitBudget); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
			w := worktreeAt(t, projects(t, f.state(c))[0], wt)
			if p, _ := w["pr"].(map[string]any); p != nil && p["state"] == "merged" && p["head"] == pr["headRefOid"] {
				return w["removal"].(string)
			}
		}
		t.Fatal("the Worktree never showed its merged PR")
		return ""
	}
	if r := removal(); r != "" {
		t.Fatalf("removal %q, want none for a PR merged at HEAD", r)
	}

	commitFile(t, wt, "later.txt", "2\n")
	if r := removal(); r != "its branch isn't merged into main" {
		t.Errorf("removal %q after a commit the PR lacks, want the branch not merged", r)
	}
	pr["headRefOid"] = strings.TrimSpace(git(t, wt, "rev-parse", "HEAD"))
	g.setPRs([]map[string]any{pr})
	if r := removal(); r != "" {
		t.Fatalf("removal %q, want none once the PR has that commit too", r)
	}
	if status, msg := f.removeWorktree(c, repo, wt, true); status != http.StatusNoContent {
		t.Errorf("remove: status %d %q, want 204", status, msg)
	}
}
