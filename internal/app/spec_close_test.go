package app_test

import (
	"encoding/json"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Close Spec and Reopen Spec on the Feature page (#297, ADR-0016): fh
// closes a Spec whose Tickets are all closed, and reopens one that was
// closed while a Ticket is still open.

// shippedIssues are Spec #10 in state spec, with Tickets #11 and #12 in
// state tickets.
func shippedIssues(spec, tickets string, labels ...string) []ghIssue {
	return []ghIssue{
		{Number: 10, Title: "Login", State: spec, Labels: append([]string{"ready-for-agent"}, labels...), SubIssues: []int{11, 12}},
		{Number: 11, Title: "Form", State: tickets, Labels: []string{"ready-for-agent"}, Parent: 10},
		{Number: 12, Title: "Errors", State: "CLOSED", Labels: []string{"ready-for-agent"}, Parent: 10},
	}
}

// shippedPRs are the PRs of #11 and #12: #12 took the merged #7 and #5 and
// the closed, unmerged #6; #11 took the merged #3.
func shippedPRs() []map[string]any {
	return []map[string]any{
		ghPR(7, "12-errors", "MERGED"), ghPR(6, "12-errors-first-try", "CLOSED"),
		ghPR(5, "12-errors-part-one", "MERGED"), ghPR(3, "11-form", "MERGED"),
	}
}

func (f *fh) closeSpec(c *http.Client, project, feature string) (int, map[string]any) {
	f.t.Helper()
	return f.post(c, "/api/specs/close", map[string]any{"project": project, "feature": feature})
}

func (f *fh) reopenSpec(c *http.Client, project, feature string) (int, map[string]any) {
	f.t.Helper()
	return f.post(c, "/api/specs/reopen", map[string]any{"project": project, "feature": feature})
}

// closeSpecView is what the Close Spec dialog shows for feature, or why fh
// won't close its Spec, with the status.
func (f *fh) closeSpecView(c *http.Client, project, feature string) (int, map[string]any) {
	f.t.Helper()
	resp, err := c.Get(f.origin() + "/api/specs/close?project=" + url.QueryEscape(project) + "&feature=" + url.QueryEscape(feature))
	if err != nil {
		f.t.Fatal(err)
	}
	var out map[string]any
	if err := json.Unmarshal([]byte(readBody(f.t, resp)), &out); err != nil {
		f.t.Fatal(err)
	}
	return resp.StatusCode, out
}

// specFh serves issues and prs through a fake gh and adds the repo.
func specFh(t *testing.T, issues []ghIssue, prs []map[string]any) (*fh, *http.Client, string, ghFake) {
	t.Helper()
	repo := githubRepo(t)
	g := newFakeGh(t, issues, prs, true)
	f := startFh(t, t.TempDir())
	c := f.authorisedClient()
	f.addProject(c, repo)
	return f, c, repo, g
}

// issueCloses are the fake's `issue close` commands; it marks one that ran
// with no merge before it, which every Spec close is.
func issueCloses(g ghFake) string {
	return strings.TrimSpace(strings.ReplaceAll(g.issueCloses(), "before the merge: ", ""))
}

func TestCloseSpecClosesTheIssueAsCompletedAndNamesEachMergedPR(t *testing.T) {
	t.Parallel()
	f, c, repo, g := specFh(t, shippedIssues("OPEN", "CLOSED"), shippedPRs())
	g.afterClose(shippedIssues("CLOSED", "CLOSED"))
	const comment = "Shipped in PR #3, PR #5, PR #7."

	status, view := f.closeSpecView(c, repo, "10")
	if status != http.StatusOK || view["comment"] != comment || view["ref"] != "#10" || view["tracker"] != "github" {
		t.Fatalf("dialog: status %d (%v), want the comment %q for #10", status, view, comment)
	}

	status, body := f.closeSpec(c, repo, "10")

	if status != http.StatusOK || body["comment"] != comment {
		t.Fatalf("close: status %d (%v)", status, body)
	}
	// The merged PRs ascending, each once; the closed, unmerged #6 not.
	if got, want := issueCloses(g), "issue close 10 --reason completed --comment "+comment; got != want {
		t.Errorf("gh ran %q, want %q", got, want)
	}
	// A plain read shows the write: fh expired its cached read.
	if ft := featureByID(t, f.board(c, repo), "10"); ft["stage"] != "shipped" || ft["closed"] != true {
		t.Errorf("Feature %v, want Shipped", ft)
	}
}

func TestCloseSpecWithNoMergedPRAddsNoComment(t *testing.T) {
	t.Parallel()
	f, c, repo, g := specFh(t, shippedIssues("OPEN", "CLOSED"), nil)

	status, body := f.closeSpec(c, repo, "10")

	if status != http.StatusOK || body["comment"] != "" {
		t.Fatalf("close: status %d (%v), want no comment", status, body)
	}
	if got, want := issueCloses(g), "issue close 10 --reason completed"; got != want {
		t.Errorf("gh ran %q, want %q", got, want)
	}
}

func TestCloseSpecIsRefusedWithoutCallingGhUnlessEveryTicketIsClosed(t *testing.T) {
	t.Parallel()
	for name, issues := range map[string][]ghIssue{
		"a Ticket is open":       shippedIssues("OPEN", "OPEN"),
		"the Spec is closed":     shippedIssues("CLOSED", "CLOSED"),
		"the Spec has no Ticket": {{Number: 10, Title: "Login", State: "OPEN", Labels: []string{"ready-for-agent"}}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f, c, repo, g := specFh(t, issues, shippedPRs())

			status, body := f.closeSpec(c, repo, "10")

			if status != http.StatusConflict || body["error"] == "" {
				t.Errorf("close: status %d (%v), want 409 with the reason", status, body)
			}
			if status, view := f.closeSpecView(c, repo, "10"); status != http.StatusConflict {
				t.Errorf("dialog: status %d (%v), want 409", status, view)
			}
			if got := g.issueCloses(); got != "" {
				t.Errorf("gh ran %q, want no issue close", got)
			}
		})
	}
}

// The board the page shows can be a minute old: the close reads the
// tracker again and refuses when a Ticket was reopened meanwhile.
func TestCloseSpecReadsTheTrackerAgainBeforeItCloses(t *testing.T) {
	t.Parallel()
	f, c, repo, g := specFh(t, shippedIssues("OPEN", "CLOSED"), shippedPRs())
	if status, view := f.closeSpecView(c, repo, "10"); status != http.StatusOK {
		t.Fatalf("dialog: status %d (%v)", status, view)
	}
	g.setIssues(shippedIssues("OPEN", "OPEN"))

	status, body := f.closeSpec(c, repo, "10")

	if status != http.StatusConflict {
		t.Errorf("close: status %d (%v), want 409: #11 is open again", status, body)
	}
	if got := g.issueCloses(); got != "" {
		t.Errorf("gh ran %q, want no issue close", got)
	}
}

func TestAFailedCloseSpecAnswersWithGhsMessage(t *testing.T) {
	t.Parallel()
	f, c, repo, g := specFh(t, shippedIssues("OPEN", "CLOSED"), shippedPRs())
	const msg = "GraphQL: Could not resolve to an issue or pull request with the number of 10. (repository.issue)"
	g.failIssueCloses(msg)

	status, body := f.closeSpec(c, repo, "10")

	if status != http.StatusBadGateway || body["error"] != msg {
		t.Errorf("close: status %d (%v), want 502 with gh's message unchanged", status, body)
	}
}

func TestUnknownProjectOrFeatureIsNotFoundForCloseAndReopen(t *testing.T) {
	t.Parallel()
	f, c, repo, _ := specFh(t, shippedIssues("OPEN", "CLOSED"), nil)

	for name, status := range map[string]int{
		"close, no Project":  first(f.closeSpec(c, repo+"-other", "10")),
		"close, no Feature":  first(f.closeSpec(c, repo, "99")),
		"reopen, no Project": first(f.reopenSpec(c, repo+"-other", "10")),
		"reopen, no Feature": first(f.reopenSpec(c, repo, "99")),
	} {
		if status != http.StatusNotFound {
			t.Errorf("%s: status %d, want 404", name, status)
		}
	}
}

// first is the status of an answer, without its body.
func first(status int, _ map[string]any) int { return status }

func TestCloseSpecSetsALocalSpecsStatusLineInEitherForm(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct{ spec, want string }{
		"bold":  {"# Audit log\n\n**Status:** ready-for-agent\n\n## Problem Statement\n\nStatus: not this line\n", "# Audit log\n\n**Status:** closed\n\n## Problem Statement\n\nStatus: not this line\n"},
		"plain": {"# Audit log\n\nStatus: ready-for-agent\n\n## Problem Statement\n...\n", "# Audit log\n\nStatus: closed\n\n## Problem Statement\n...\n"},
		// A Spec without the line gets one, in bold, after its heading (ADR 0008).
		"no line": {"# Audit log\n\n## Problem Statement\n...\n", "# Audit log\n\n**Status:** closed\n\n## Problem Statement\n...\n"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			repo := realPath(t, newRepo(t, t.TempDir(), "shop"))
			scratch(t, repo, "audit/spec.md", tc.spec)
			scratch(t, repo, "audit/issues/01-log.md", ticket("01", "Write log", "done", "None"))
			f := startFh(t, t.TempDir())
			c := f.authorisedClient()
			f.addProject(c, repo)
			if status, view := f.closeSpecView(c, repo, "audit"); status != http.StatusOK || view["tracker"] != "local" || view["comment"] != "" {
				t.Fatalf("dialog: status %d (%v), want a local Spec with no comment", status, view)
			}

			status, body := f.closeSpec(c, repo, "audit")

			if status != http.StatusOK {
				t.Fatalf("close: status %d (%v)", status, body)
			}
			b, _ := os.ReadFile(filepath.Join(repo, ".scratch", "audit", "spec.md")) // a failed read is no match
			if string(b) != tc.want {
				t.Errorf("spec.md %q, want only its Status line set to closed: %q", b, tc.want)
			}
			if ft := featureByID(t, f.board(c, repo), "audit"); ft["stage"] != "shipped" {
				t.Errorf("Feature %v, want Shipped", ft)
			}
		})
	}
}

func TestReopenSpecReopensTheIssueAndTheFeatureReadsAtItsEarliestOpenTicketsStage(t *testing.T) {
	t.Parallel()
	// Spec #10 was closed while #11 is open; #11 has an Open PR, so it is
	// at Review.
	prs := []map[string]any{ghPR(4, "11-form", "OPEN")}
	f, c, repo, g := specFh(t, shippedIssues("CLOSED", "OPEN"), prs)
	g.afterReopen(shippedIssues("OPEN", "OPEN"))
	if ft := featureByID(t, f.board(c, repo), "10"); ft["stage"] != "shipped" || ft["note"] != "Spec closed with Ticket #11 open" {
		t.Fatalf("Feature %v, want Shipped with the closed-early Note", ft)
	}

	status, body := f.reopenSpec(c, repo, "10")

	if status != http.StatusOK || body["stage"] != "review" {
		t.Fatalf("reopen: status %d (%v), want the Feature at review", status, body)
	}
	if got, want := strings.TrimSpace(g.issueReopens()), "issue reopen 10"; got != want {
		t.Errorf("gh ran %q, want %q", got, want)
	}
	if ft := featureByID(t, f.board(c, repo), "10"); ft["stage"] != "review" || ft["closed"] != false {
		t.Errorf("Feature %v, want open and at Review, the Stage of #11", ft)
	}
}

func TestReopenSpecIsRefusedWithoutCallingGhUnlessTheSpecWasClosedEarly(t *testing.T) {
	t.Parallel()
	for name, issues := range map[string][]ghIssue{
		"every Ticket is closed": shippedIssues("CLOSED", "CLOSED"),
		"the Spec is open":       shippedIssues("OPEN", "OPEN"),
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f, c, repo, g := specFh(t, issues, nil)

			status, body := f.reopenSpec(c, repo, "10")

			if status != http.StatusConflict || body["error"] == "" {
				t.Errorf("reopen: status %d (%v), want 409 with the reason", status, body)
			}
			if got := g.issueReopens(); got != "" {
				t.Errorf("gh ran %q, want no issue reopen", got)
			}
		})
	}
}

func TestAFailedReopenSpecAnswersWithGhsMessage(t *testing.T) {
	t.Parallel()
	f, c, repo, g := specFh(t, shippedIssues("CLOSED", "OPEN"), nil)
	const msg = "GraphQL: Could not reopen the issue. (reopenIssue)"
	g.failIssueReopens(msg)

	status, body := f.reopenSpec(c, repo, "10")

	if status != http.StatusBadGateway || body["error"] != msg {
		t.Errorf("reopen: status %d (%v), want 502 with gh's message unchanged", status, body)
	}
}

// ADR 0008 lists no reopen for local markdown.
func TestReopenSpecIsNotOfferedForALocalSpec(t *testing.T) {
	t.Parallel()
	repo := realPath(t, newRepo(t, t.TempDir(), "shop"))
	const spec = "# Audit log\n\n**Status:** closed\n"
	scratch(t, repo, "audit/spec.md", spec)
	scratch(t, repo, "audit/issues/01-log.md", ticket("01", "Write log", "ready-for-agent", "None"))
	f := startFh(t, t.TempDir())
	c := f.authorisedClient()
	f.addProject(c, repo)

	status, body := f.reopenSpec(c, repo, "audit")

	if status != http.StatusBadRequest || body["error"] == "" {
		t.Errorf("reopen: status %d (%v), want 400", status, body)
	}
	b, _ := os.ReadFile(filepath.Join(repo, ".scratch", "audit", "spec.md")) // a failed read is no match
	if string(b) != spec {
		t.Errorf("spec.md %q, want it unchanged", b)
	}
}

// Closing the Spec steps Autopilot at once, so the retro of a Feature in
// Now that Autopilot worked on starts without waiting for the next tick.
func TestCloseSpecStartsTheRetroOfAFeatureInNowAtOnce(t *testing.T) {
	t.Parallel()
	issues := func(spec, ticket string) []ghIssue {
		return []ghIssue{
			{Number: 10, Title: "Login", State: spec, Labels: []string{"roadmap:now", "ready-for-agent"}, SubIssues: []int{11}},
			{Number: 11, Title: "Form", State: ticket, Labels: []string{"ready-for-agent"}, Parent: 10},
		}
	}
	g := newFakeGh(t, issues("OPEN", "OPEN"), nil, true)
	// Autopilot's own look is an hour apart: a step now is the close's.
	f := startSlowAutopilotFh(t, script{"default": []any{map[string]any{"say": "ok"}}}, "done")
	c := f.authorisedClient()
	repo := githubOriginRepo(t)
	f.addProject(c, repo)
	f.setAutopilot(c, repo, true)
	// Autopilot works on #11, so the Feature is one it worked on.
	work := f.waitAutopilotSessions(c, 1)[0]
	workID, _ := work["id"].(string)
	f.waitTurnEnded(c, workID)
	// #11's PR is merged by hand, outside fh: no step follows.
	g.setIssues(issues("OPEN", "CLOSED"))
	g.setPRs([]map[string]any{ghPR(5, "11-form", "MERGED")})
	g.afterClose(issues("CLOSED", "CLOSED"))
	boardRefresh(t, f, c, repo)
	if status, view := f.closeSpecView(c, repo, "10"); status != http.StatusOK || view["retro"] != true {
		t.Fatalf("dialog: status %d (%v), want it to say Autopilot starts the retro", status, view)
	}
	// The Inbox item says the same (#298).
	if item := f.waitCloseSpecItems(c, "10")["10"]; item["retro"] != true {
		t.Fatalf("Inbox item %v, want it to say Autopilot starts the retro", item)
	}

	status, body := f.closeSpec(c, repo, "10")

	if status != http.StatusOK || body["retro"] != true {
		t.Fatalf("close: status %d (%v), want retro", status, body)
	}
	retro := f.waitSessionOf(c, "10", workID)
	if got := f.waitPrompts(c, retro["id"].(string), 1); firstLine(got[0]) != "/retro #10" {
		t.Errorf("prompt %q, want the retro of Spec #10", got[0])
	}
	f.waitTurnEnded(c, retro["id"].(string))
}

// Outside Now Autopilot starts nothing, and the dialog says why.
func TestCloseSpecOutsideNowSaysThatAutopilotStartsNoRetro(t *testing.T) {
	t.Parallel()
	g := newFakeGh(t, shippedIssues("OPEN", "CLOSED", "roadmap:next"), shippedPRs(), true)
	g.afterClose(shippedIssues("CLOSED", "CLOSED", "roadmap:next"))
	f := startSlowAutopilotFh(t, script{"default": []any{map[string]any{"say": "ok"}}}, "done")
	c := f.authorisedClient()
	repo := githubRepo(t)
	f.addProject(c, repo)
	f.setAutopilot(c, repo, true)

	status, view := f.closeSpecView(c, repo, "10")
	if status != http.StatusOK || view["retro"] != false || !strings.Contains(view["noRetro"].(string), "isn't in Now") {
		t.Fatalf("dialog: status %d (%v), want no retro: not in Now", status, view)
	}
	status, body := f.closeSpec(c, repo, "10")

	if status != http.StatusOK || body["retro"] != false {
		t.Fatalf("close: status %d (%v), want no retro", status, body)
	}
	if got := f.autopilotSessions(c); len(got) != 0 {
		t.Errorf("Autopilot started %v, want nothing outside Now", got)
	}
}
