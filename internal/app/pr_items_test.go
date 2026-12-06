package app_test

import (
	"cmp"
	"net/http"
	"net/url"
	"slices"
	"testing"
	"time"
)

// Merge PR #N in the Inbox (#292, ADR-0016): the snapshot's prItems hold
// one item for every Open, non-Draft Ticket PR whose checks passed.

// itemIssues are Spec #10 with Tickets #11 and #12. The tests change PR #5
// of #11; PR #6 of #12 always gets an item, so a test that expects none
// for #5 knows fh has worked the items out.
var itemIssues = []ghIssue{
	{Number: 10, Title: "Login", State: "OPEN", Labels: []string{"ready-for-agent"}, SubIssues: []int{11, 12}},
	{Number: 11, Title: "Form", State: "OPEN", Labels: []string{"ready-for-agent"}, Parent: 10},
	{Number: 12, Title: "Errors", State: "OPEN", Labels: []string{"ready-for-agent"}, Parent: 10},
}

// alwaysGreenPR is PR #6 of Ticket #12, with its check passed.
func alwaysGreenPR() map[string]any {
	pr := ghPR(6, "12-errors", "OPEN", namedCheck("ubuntu", "COMPLETED", "SUCCESS"))
	pr["title"] = "Errors"
	pr["headRefOid"] = "beef123"
	return pr
}

// waitPRItems waits until the snapshot's Merge items are those of the PRs
// want, in any order, and returns them by PR number.
func (f *fh) waitPRItems(c *http.Client, want ...int) map[int]map[string]any {
	f.t.Helper()
	return waitItems(f, c, "merge", func(it map[string]any) int {
		return int(it["pr"].(map[string]any)["number"].(float64))
	}, want)
}

// waitItems waits until the snapshot's Inbox items of kind are those with
// the keys want, in any order, and returns them by key.
func waitItems[K cmp.Ordered](f *fh, c *http.Client, kind string, key func(map[string]any) K, want []K) map[K]map[string]any {
	f.t.Helper()
	slices.Sort(want)
	var got []K
	for deadline := time.Now().Add(waitBudget); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) { //nolint:forbidigo // polls inside a deadline loop
		items := map[K]map[string]any{}
		got = []K{}
		for _, it := range objects(f.t, f.state(c), "prItems") {
			if it["kind"] != kind {
				continue
			}
			items[key(it)] = it
			got = append(got, key(it))
		}
		slices.Sort(got)
		if slices.Equal(got, want) {
			return items
		}
	}
	f.t.Fatalf("Inbox has %s items for %v, want %v", kind, got, want)
	return nil
}

func TestAGreenTicketPROpenedByHandGetsAMergeItem(t *testing.T) {
	t.Parallel()
	pr := mergeablePR()
	pr["body"] = "Closes #11"
	f, c, repo, _ := itemFh(t, pr)

	item := f.waitPRItems(c, 5, 6)[5]

	want := map[string]any{"kind": "merge", "project": repo, "feature": "10", "featureTitle": "Login",
		"ticket": "11", "ticketTitle": "Form", "branch": "11-form", "closesTicket": true}
	for k, v := range want {
		if item[k] != v {
			t.Errorf("item %s = %v, want %v", k, item[k], v)
		}
	}
	// No Session and no Autopilot history: a PR opened by hand.
	if item["autopilot"] != nil || item["session"] != nil || item["looksGood"] != nil {
		t.Errorf("item %v, want no Autopilot, Session or Looks good", item)
	}
	checks, _ := item["checks"].([]any)
	if len(checks) != 1 || checks[0].(map[string]any)["name"] != "ubuntu" {
		t.Errorf("checks %v, want the one passed check by name", item["checks"])
	}
}

func TestAPRThatFhWouldNotMergeGetsNoMergeItem(t *testing.T) {
	t.Parallel()
	with := func(change func(map[string]any)) map[string]any {
		pr := mergeablePR()
		change(pr)
		return pr
	}
	// A Ticket PR that changes a screen, opened by hand too, waits for
	// Looks good at Screenshot review.
	screen := with(func(map[string]any) {})
	for name, pr := range map[string]map[string]any{
		"changes a screen, before Looks good": screen,
		"running check": with(func(p map[string]any) {
			p["statusCheckRollup"] = []map[string]any{namedCheck("ubuntu", "COMPLETED", "SUCCESS"), namedCheck("macos", "IN_PROGRESS", "")}
		}),
		"failed check": with(func(p map[string]any) {
			p["statusCheckRollup"] = []map[string]any{namedCheck("ubuntu", "COMPLETED", "FAILURE")}
		}),
		"no checks":    with(func(p map[string]any) { p["statusCheckRollup"] = []map[string]any{} }),
		"Draft":        with(func(p map[string]any) { p["isDraft"] = true }),
		"merged":       with(func(p map[string]any) { p["state"] = "MERGED" }),
		"of no Ticket": with(func(p map[string]any) { p["headRefName"] = "tidy-readme" }),
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f, c, _ := itemFhWith(t, pr, func(g ghFake) {
				if name == "changes a screen, before Looks good" {
					g.setPRView(5, []string{"web/src/Board.tsx"}, "Adds the badge.")
				}
			})

			f.waitPRItems(c, 6)
		})
	}
}

func TestAPRThatChangesAScreenGetsItsMergeItemAfterLooksGood(t *testing.T) {
	t.Parallel()
	f, c, repo, g, s := reviewed(t, []string{"web/src/Board.tsx"}, "", nil)
	f.lastStop(c, repo)
	pr := mergeablePR()
	pr["headRefName"] = s["title"]
	g.setPRs([]map[string]any{pr})
	// A board Refresh reads the green PR.
	get(t, c, f.origin()+"/api/board?refresh=1&project="+url.QueryEscape(repo))
	if status, view := f.mergeView(c, repo, 5); status != http.StatusConflict || view["reason"] != "screenshot-review" {
		t.Fatalf("dialog: status %d (%v), want 409 with the Screenshot review reason", status, view)
	}

	if status, body := f.post(c, "/api/autopilot/looks-good", map[string]any{"project": repo, "feature": "10", "ticket": "11"}); status != http.StatusNoContent {
		t.Fatalf("looks good: status %d (%v)", status, body)
	}

	item := f.waitPRItems(c, 5)[5]
	if item["looksGood"] != true || item["autopilot"] != true || item["session"] != s["id"] {
		t.Errorf("item %v, want Looks good, Autopilot's PR and its Session %v", item, s["id"])
	}
}

func TestAMergedPRLosesItsMergeItemAtOnce(t *testing.T) {
	t.Parallel()
	f, c, repo, g := itemFh(t, mergeablePR())
	f.waitPRItems(c, 5, 6)
	merged := mergeablePR()
	merged["state"] = "MERGED"
	g.afterMerge(itemIssues, []map[string]any{merged, alwaysGreenPR()})

	if status, body := f.merge(c, repo, 5, greenHead); status != http.StatusOK {
		t.Fatalf("merge: status %d (%v)", status, body)
	}

	f.waitPRItems(c, 6)
}

// itemFh serves itemIssues, pr and alwaysGreenPR through a fake gh and
// adds the repo. Its Autopilot looks an hour apart, so an item that shows
// or goes is fh's answer to the change, not the next tick.
func itemFh(t *testing.T, pr map[string]any) (*fh, *http.Client, string, ghFake) {
	t.Helper()
	var g ghFake
	f, c, repo := itemFhWith(t, pr, func(fake ghFake) { g = fake })
	return f, c, repo, g
}

// itemFhWith is itemFh; setup changes the fake gh before fh reads it.
func itemFhWith(t *testing.T, pr map[string]any, setup func(ghFake)) (*fh, *http.Client, string) {
	t.Helper()
	repo := githubRepo(t)
	g := newFakeGh(t, itemIssues, []map[string]any{pr, alwaysGreenPR()}, true)
	setup(g)
	f := startSlowAutopilotFh(t, script{"default": []any{map[string]any{"say": "ok"}}}, "done")
	c := f.authorisedClient()
	f.addProject(c, repo)
	return f, c, repo
}
