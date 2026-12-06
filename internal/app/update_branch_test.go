package app_test

import (
	"net/http"
	"strings"
	"testing"
	"time"
)

// Update branch for a PR that is behind main (#293, ADR-0016): a PR whose
// mergeStateStatus is BEHIND shows Update branch in place of Merge. One
// click runs `gh pr update-branch`, and Merge is back once the new checks
// passed.

// behindPR is mergeablePR with its branch behind main.
func behindPR() map[string]any {
	pr := mergeablePR()
	pr["mergeStateStatus"] = "BEHIND"
	return pr
}

// updatedHead is the merge commit Update branch adds to behindPR.
const updatedHead = "e81d4b3"

// updatedPR is behindPR after Update branch: a new head, up to date, with
// its check as conclusion says ("" for one that still runs).
func updatedPR(conclusion string) map[string]any {
	pr := mergeablePR()
	pr["headRefOid"] = updatedHead
	pr["mergeStateStatus"] = "BLOCKED"
	pr["statusCheckRollup"] = []map[string]any{namedCheck("ubuntu", "IN_PROGRESS", "")}
	if conclusion != "" {
		pr["mergeStateStatus"] = "CLEAN"
		pr["statusCheckRollup"] = []map[string]any{namedCheck("ubuntu", "COMPLETED", conclusion)}
	}
	return pr
}

func (f *fh) updateBranch(c *http.Client, project string, n int) (int, map[string]any) {
	f.t.Helper()
	return f.post(c, "/api/prs/update-branch", map[string]any{"project": project, "number": n})
}

// ticketPR is the newest PR on the row of Ticket ticket of Spec #10, as
// the board serves it after a Refresh.
func (f *fh) ticketPR(c *http.Client, project, ticket string) map[string]any {
	f.t.Helper()
	board := boardRefresh(f.t, f, c, project)
	for _, feat := range objects(f.t, board, "features") {
		for _, tk := range objects(f.t, feat, "tickets") {
			if tk["number"] == ticket {
				return objects(f.t, tk, "prs")[0]
			}
		}
	}
	f.t.Fatalf("board has no Ticket #%s", ticket)
	return nil
}

// waitPRItemWhere waits until PR n's Inbox item is as ok says.
func (f *fh) waitPRItemWhere(c *http.Client, n int, ok func(map[string]any) bool) map[string]any {
	f.t.Helper()
	var last map[string]any
	for deadline := time.Now().Add(waitBudget); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) { //nolint:forbidigo // polls inside a deadline loop
		for _, it := range objects(f.t, f.state(c), "prItems") {
			if int(it["pr"].(map[string]any)["number"].(float64)) == n {
				if last = it; ok(it) {
					return it
				}
			}
		}
	}
	f.t.Fatalf("PR #%d's Inbox item is %v", n, last)
	return nil
}

func TestABehindPRShowsUpdateBranchInPlaceOfMerge(t *testing.T) {
	t.Parallel()
	f, c, repo, g := mergeFh(t, behindPR())

	if pr := f.ticketPR(c, repo, "11"); pr["merge"] != "behind" {
		t.Errorf("Ticket row's PR %v, want merge = behind", pr)
	}
	if status, view := f.mergeView(c, repo, 5); status != http.StatusConflict || view["reason"] != "behind" {
		t.Errorf("Merge dialog: status %d (%v), want 409 with the reason behind", status, view)
	}
	if status, body := f.merge(c, repo, 5, greenHead); status != http.StatusConflict || body["reason"] != "behind" {
		t.Errorf("merge: status %d (%v), want 409 with the reason behind", status, body)
	}
	if got := g.merges(); got != "" {
		t.Errorf("gh merged a PR that is behind main: %q", got)
	}
}

func TestUpdateBranchRunsGhPRUpdateBranch(t *testing.T) {
	t.Parallel()
	f, c, repo, g := mergeFh(t, behindPR())
	g.afterBranchUpdate([]map[string]any{updatedPR("")})

	status, body := f.updateBranch(c, repo, 5)

	if status != http.StatusOK {
		t.Fatalf("update branch: status %d (%v)", status, body)
	}
	// A merge commit, GitHub's default: no --rebase.
	if got := strings.TrimSpace(g.branchUpdates()); got != "pr update-branch 5" {
		t.Errorf("gh ran %q, want %q", got, "pr update-branch 5")
	}
	// The caches were read again: the row shows the new head, and neither
	// Update branch nor Merge while its checks run.
	pr := f.ticketPR(c, repo, "11")
	if pr["head"] != updatedHead || pr["merge"] != "updated" || pr["checks"] != "running" {
		t.Errorf("Ticket row's PR %v, want head %s, merge = updated, checks running", pr, updatedHead)
	}
	if status, view := f.mergeView(c, repo, 5); status != http.StatusConflict || view["reason"] != "checks" {
		t.Errorf("Merge dialog: status %d (%v), want 409 for the running checks", status, view)
	}
}

func TestMergeShowsAgainOnceTheNewChecksPassed(t *testing.T) {
	t.Parallel()
	f, c, repo, g := mergeFh(t, behindPR())
	g.afterBranchUpdate([]map[string]any{updatedPR("")})
	if status, body := f.updateBranch(c, repo, 5); status != http.StatusOK {
		t.Fatalf("update branch: status %d (%v)", status, body)
	}

	g.setPRs([]map[string]any{updatedPR("SUCCESS")})

	if pr := f.ticketPR(c, repo, "11"); pr["merge"] != nil || pr["checks"] != "passed" {
		t.Errorf("Ticket row's PR %v, want checks passed and no merge state", pr)
	}
	if status, view := f.mergeView(c, repo, 5); status != http.StatusOK || view["head"] != updatedHead {
		t.Errorf("Merge dialog: status %d (%v), want the dialog at %s", status, view, updatedHead)
	}
}

func TestMergeStaysAwayWhileNotAllOfTheNewChecksAreListed(t *testing.T) {
	t.Parallel()
	// The PR had two checks. After the update GitHub lists the fast one,
	// passed, before the slow one: that is not "the new checks passed".
	both := []map[string]any{namedCheck("ubuntu", "COMPLETED", "SUCCESS"), namedCheck("macos", "COMPLETED", "SUCCESS")}
	behind := behindPR()
	behind["statusCheckRollup"] = both
	first := updatedPR("SUCCESS")
	f, c, repo, g := mergeFh(t, behind)
	g.afterBranchUpdate([]map[string]any{first})
	if status, body := f.updateBranch(c, repo, 5); status != http.StatusOK {
		t.Fatalf("update branch: status %d (%v)", status, body)
	}

	if pr := f.ticketPR(c, repo, "11"); pr["merge"] != "updated" {
		t.Errorf("Ticket row's PR %v, want merge = updated with one of two checks listed", pr)
	}
	if status, view := f.mergeView(c, repo, 5); status != http.StatusConflict || view["reason"] != "checks" {
		t.Errorf("Merge dialog: status %d (%v), want 409 until both checks are there", status, view)
	}

	all := updatedPR("SUCCESS")
	all["statusCheckRollup"] = both
	g.setPRs([]map[string]any{all})
	if pr := f.ticketPR(c, repo, "11"); pr["merge"] != nil || pr["checks"] != "passed" {
		t.Errorf("Ticket row's PR %v, want checks passed and no merge state", pr)
	}
}

func TestAFailedUpdateBranchAnswersWithGhsOwnError(t *testing.T) {
	t.Parallel()
	f, c, repo, g := mergeFh(t, behindPR())
	const stderr = "GraphQL: Resource not accessible by integration (updatePullRequestBranch)"
	g.failBranchUpdates(stderr)

	status, body := f.updateBranch(c, repo, 5)

	if status != http.StatusBadGateway {
		t.Errorf("update branch: status %d, want 502", status)
	}
	if msg := body["error"]; msg != stderr {
		t.Errorf("error %q, want gh's message unchanged: %q", msg, stderr)
	}
	// Nothing changed, so Update branch still shows.
	if pr := f.ticketPR(c, repo, "11"); pr["merge"] != "behind" {
		t.Errorf("Ticket row's PR %v, want merge = behind after the failed update", pr)
	}
}

func TestUpdateBranchIsRefusedWithoutCallingGhForAPRItIsNotFor(t *testing.T) {
	t.Parallel()
	with := func(change func(map[string]any)) map[string]any {
		pr := behindPR()
		change(pr)
		return pr
	}
	for name, tc := range map[string]struct {
		pr     map[string]any
		reason string
	}{
		"up to date": {mergeablePR(), "up-to-date"},
		"running check": {with(func(p map[string]any) {
			p["statusCheckRollup"] = []map[string]any{namedCheck("ubuntu", "IN_PROGRESS", "")}
		}), "checks"},
		"failed check": {with(func(p map[string]any) {
			p["statusCheckRollup"] = []map[string]any{namedCheck("ubuntu", "COMPLETED", "FAILURE")}
		}), "checks"},
		"Draft":  {with(func(p map[string]any) { p["isDraft"] = true }), "state"},
		"merged": {with(func(p map[string]any) { p["state"] = "MERGED" }), "state"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f, c, repo, g := mergeFh(t, tc.pr)

			status, body := f.updateBranch(c, repo, 5)

			if status != http.StatusConflict || body["reason"] != tc.reason {
				t.Errorf("update branch: status %d (%v), want 409 with the reason %s", status, body, tc.reason)
			}
			if got := g.branchUpdates(); got != "" {
				t.Errorf("gh ran %q, want no update", got)
			}
		})
	}
}

func TestUpdateBranchReadsThePRAgainFirst(t *testing.T) {
	t.Parallel()
	f, c, repo, g := mergeFh(t, behindPR())
	f.ticketPR(c, repo, "11") // fh's cache holds the PR as behind
	g.setPRs([]map[string]any{mergeablePR()})

	status, body := f.updateBranch(c, repo, 5)

	if status != http.StatusConflict || body["reason"] != "up-to-date" {
		t.Errorf("update branch: status %d (%v), want 409: the PR is up to date by now", status, body)
	}
	if got := g.branchUpdates(); got != "" {
		t.Errorf("gh ran %q, want no update", got)
	}
}

func TestABehindPRsMergeItemOffersUpdateBranchAndStaysWhileTheNewChecksRun(t *testing.T) {
	t.Parallel()
	f, c, repo, g := itemFh(t, behindPR())
	if item := f.waitPRItems(c, 5, 6)[5]; item["pr"].(map[string]any)["merge"] != "behind" {
		t.Fatalf("item %v, want its PR as behind", item)
	}
	g.afterBranchUpdate([]map[string]any{updatedPR(""), alwaysGreenPR()})

	if status, body := f.updateBranch(c, repo, 5); status != http.StatusOK {
		t.Fatalf("update branch: status %d (%v)", status, body)
	}

	// The item is there at once, without a tick, with the running check.
	item := f.waitPRItemWhere(c, 5, func(it map[string]any) bool { return it["pr"].(map[string]any)["merge"] == "updated" })
	checks, _ := item["checks"].([]any)
	if len(checks) != 1 || checks[0].(map[string]any)["result"] != "running" {
		t.Errorf("checks %v, want the one running check", item["checks"])
	}

	// The checks passed, and a board Refresh reads them: Merge is back in
	// the item without waiting for the next tick.
	g.setPRs([]map[string]any{updatedPR("SUCCESS"), alwaysGreenPR()})
	boardRefresh(t, f, c, repo)
	f.waitPRItemWhere(c, 5, func(it map[string]any) bool {
		pr := it["pr"].(map[string]any)
		return pr["merge"] == nil && pr["checks"] == "passed" && pr["head"] == updatedHead
	})
}

func TestAPRWithARunningCheckThatFhDidNotUpdateGetsNoItem(t *testing.T) {
	t.Parallel()
	// The same PR as after an update, but nobody clicked Update branch.
	f, c, _, _ := itemFh(t, updatedPR(""))

	f.waitPRItems(c, 6)
}
