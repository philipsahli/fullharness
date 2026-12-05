package app_test

import (
	"net/http"
	"reflect"
	"testing"
)

// Close Spec #N in the Inbox (#298, ADR-0016): the snapshot's prItems hold
// one closeSpec item for every open Spec whose Tickets are all closed.

// alwaysClosable are Spec #20 with its closed Ticket #21. Its item is
// always there, so a test that expects none for Spec #10 knows fh has
// worked the items out.
var alwaysClosable = []ghIssue{
	{Number: 20, Title: "Audit log", State: "OPEN", Labels: []string{"ready-for-agent"}, SubIssues: []int{21}},
	{Number: 21, Title: "Write log", State: "CLOSED", Labels: []string{"ready-for-agent"}, Parent: 20},
}

// waitCloseSpecItems waits until the snapshot's Close Spec items are those
// of the Features want, in any order, and returns them by Feature.
func (f *fh) waitCloseSpecItems(c *http.Client, want ...string) map[string]map[string]any {
	f.t.Helper()
	return waitItems(f, c, "closeSpec", func(it map[string]any) string {
		id, _ := it["feature"].(string) // an item without one has the key ""
		return id
	}, want)
}

func TestASpecWhoseTicketsAreAllClosedGetsACloseSpecItem(t *testing.T) {
	t.Parallel()
	f, c, repo, _ := specFh(t, shippedIssues("OPEN", "CLOSED"), shippedPRs())

	item := f.waitCloseSpecItems(c, "10")["10"]

	want := map[string]any{"kind": "closeSpec", "project": repo, "feature": "10", "featureTitle": "Login", "ref": "#10"}
	for k, v := range want {
		if item[k] != v {
			t.Errorf("item %s = %v, want %v", k, item[k], v)
		}
	}
	// Each Ticket with its merged PRs ascending; the closed, unmerged #6 not.
	tickets := []any{
		map[string]any{"number": "11", "title": "Form", "merged": []any{3.0}},
		map[string]any{"number": "12", "title": "Errors", "merged": []any{5.0, 7.0}},
	}
	if !reflect.DeepEqual(item["tickets"], tickets) {
		t.Errorf("tickets %v, want %v", item["tickets"], tickets)
	}
	// Not in Now: the retro isn't Autopilot's next step. And the item is
	// of a Spec, not of a PR.
	if item["retro"] != nil || item["pr"] != nil || item["ticket"] != nil {
		t.Errorf("item %v, want no retro, PR or Ticket", item)
	}
}

func TestASpecFhWouldNotCloseGetsNoCloseSpecItem(t *testing.T) {
	t.Parallel()
	for name, issues := range map[string][]ghIssue{
		"a Ticket is open":       shippedIssues("OPEN", "OPEN"),
		"the Spec is closed":     shippedIssues("CLOSED", "CLOSED"),
		"the Spec has no Ticket": {{Number: 10, Title: "Login", State: "OPEN", Labels: []string{"ready-for-agent"}}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f, c, _, _ := specFh(t, append(issues, alwaysClosable...), shippedPRs())

			f.waitCloseSpecItems(c, "20")
		})
	}
}

func TestAClosedSpecLosesItsCloseSpecItemAtOnce(t *testing.T) {
	t.Parallel()
	open := append(shippedIssues("OPEN", "CLOSED"), alwaysClosable...)
	repo := githubRepo(t)
	g := newFakeGh(t, open, shippedPRs(), true)
	g.afterClose(append(shippedIssues("CLOSED", "CLOSED"), alwaysClosable...))
	// Autopilot looks an hour apart: the item goes with the close, not
	// with the next tick.
	f := startSlowAutopilotFh(t, script{"default": []any{map[string]any{"say": "ok"}}}, "done")
	c := f.authorisedClient()
	f.addProject(c, repo)
	f.waitCloseSpecItems(c, "10", "20")

	if status, body := f.closeSpec(c, repo, "10"); status != http.StatusOK {
		t.Fatalf("close: status %d (%v)", status, body)
	}

	f.waitCloseSpecItems(c, "20")
}

// A local markdown Spec has no gh read; it gets its item all the same.
func TestALocalSpecWhoseTicketsAreAllDoneGetsACloseSpecItem(t *testing.T) {
	t.Parallel()
	repo := realPath(t, newRepo(t, t.TempDir(), "shop"))
	scratch(t, repo, "audit/spec.md", "# Audit log\n\n**Status:** ready-for-agent\n")
	scratch(t, repo, "audit/issues/01-log.md", ticket("01", "Write log", "done", "None"))
	scratch(t, repo, "login/spec.md", "# Login\n\n**Status:** ready-for-agent\n")
	scratch(t, repo, "login/issues/01-form.md", ticket("01", "Form", "ready-for-agent", "None"))
	f := startFh(t, t.TempDir())
	c := f.authorisedClient()
	f.addProject(c, repo)

	item := f.waitCloseSpecItems(c, "audit")["audit"]

	if item["featureTitle"] != "Audit log" || item["ref"] != ".scratch/audit/spec.md" {
		t.Errorf("item %v, want Audit log with its spec.md as the Ref", item)
	}
	tickets := []any{map[string]any{"number": "01", "title": "Write log", "merged": []any{}}}
	if !reflect.DeepEqual(item["tickets"], tickets) {
		t.Errorf("tickets %v, want %v", item["tickets"], tickets)
	}
}

// A local markdown board needs gh only for its PRs: with gh failing, the
// Feature page still offers Close Spec, and so does the Inbox.
func TestALocalSpecGetsItsCloseSpecItemWhileGhFails(t *testing.T) {
	t.Parallel()
	repo := githubRepo(t)
	newFakeGh(t, nil, nil, false) // not logged in: every gh read fails
	scratch(t, repo, "audit/spec.md", "# Audit log\n\n**Status:** ready-for-agent\n")
	scratch(t, repo, "audit/issues/01-log.md", ticket("01", "Write log", "done", "None"))
	f := startFh(t, t.TempDir())
	c := f.authorisedClient()
	f.addProject(c, repo)
	if b := f.board(c, repo); b["tracker"] != "local" {
		t.Fatalf("board %v, want a local markdown board", b)
	}

	f.waitCloseSpecItems(c, "audit")
}

// fh closed the Spec itself, so the item goes without a new read of the
// tracker: with gh failing after the close, fh has only its last items.
func TestAClosedSpecLosesItsCloseSpecItemWhileGhFails(t *testing.T) {
	t.Parallel()
	repo := githubRepo(t)
	g := newFakeGh(t, append(shippedIssues("OPEN", "CLOSED"), alwaysClosable...), shippedPRs(), true)
	g.failReadsAfterClose()
	f := startSlowAutopilotFh(t, script{"default": []any{map[string]any{"say": "ok"}}}, "done")
	c := f.authorisedClient()
	f.addProject(c, repo)
	f.waitCloseSpecItems(c, "10", "20")

	if status, body := f.closeSpec(c, repo, "10"); status != http.StatusOK {
		t.Fatalf("close: status %d (%v)", status, body)
	}

	f.waitCloseSpecItems(c, "20")
}
