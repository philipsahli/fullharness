package app_test

import (
	"net/http"
	"testing"
	"time"
)

// Close Ticket on the Feature page (#442, ADR 0008): fh closes an open
// Ticket whose PR is merged, which no longer counts as Startable.

func (f *fh) closeTicket(c *http.Client, project, feature, ticket string) (int, map[string]any) {
	f.t.Helper()
	return f.post(c, "/api/tickets/close", map[string]any{"project": project, "feature": feature, "ticket": ticket})
}

func TestCloseTicketClosesAnOpenTicketWithAMergedPRAndNamesThePR(t *testing.T) {
	t.Parallel()
	// #11 took the merged #3 and the newer merged #8; its issue stayed open.
	f, c, repo, g := specFh(t, shippedIssues("OPEN", "OPEN"), append(shippedPRs(), ghPR(8, "11-form-fix", "MERGED")))
	g.afterClose(shippedIssues("OPEN", "CLOSED"))

	status, body := f.closeTicket(c, repo, "10", "11")

	if status != http.StatusNoContent {
		t.Fatalf("close: status %d (%v)", status, body)
	}
	if got, want := issueCloses(g), "issue close 11 --reason completed --comment Merged in PR #8."; got != want {
		t.Errorf("gh ran %q, want %q", got, want)
	}
	// A plain read shows the write: fh expired its cached read.
	if tk := ticketByNumber(t, featureByID(t, f.board(c, repo), "10"), "11"); tk["closed"] != true {
		t.Errorf("Ticket %v, want closed", tk)
	}
}

func TestCloseTicketIsRefusedWithoutCallingGhUnlessTheTicketIsOpenWithAMergedPR(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		ticket string
		prs    []map[string]any
		status int
	}{
		"the Ticket is closed":        {"12", shippedPRs(), http.StatusConflict},
		"no PR of it is merged":       {"11", []map[string]any{ghPR(3, "11-form", "CLOSED")}, http.StatusConflict},
		"its newest PR is still open": {"11", []map[string]any{ghPR(3, "11-form", "MERGED"), ghPR(4, "11-form-more", "OPEN")}, http.StatusConflict},
		"no such Ticket":              {"99", shippedPRs(), http.StatusNotFound},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f, c, repo, g := specFh(t, shippedIssues("OPEN", "OPEN"), tc.prs)

			status, body := f.closeTicket(c, repo, "10", tc.ticket)

			if status != tc.status || body["error"] == "" {
				t.Errorf("close: status %d (%v), want %d with the reason", status, body, tc.status)
			}
			if got := g.issueCloses(); got != "" {
				t.Errorf("gh ran %q, want no issue close", got)
			}
		})
	}
}

// Closing #11 unblocks #12, and Autopilot starts it at once, as after a merge.
func TestCloseTicketStepsAutopilotAtOnce(t *testing.T) {
	t.Parallel()
	issues := func(state string) []ghIssue {
		return []ghIssue{
			{Number: 10, Title: "Login", State: "OPEN", Labels: []string{"roadmap:now", "ready-for-agent"}, SubIssues: []int{11, 12}},
			{Number: 11, Title: "Form", State: state, Labels: []string{"ready-for-agent"}, Parent: 10},
			{Number: 12, Title: "Errors", State: "OPEN", Labels: []string{"ready-for-agent"}, Parent: 10, BlockedBy: map[int]string{11: state}},
		}
	}
	g := newFakeGh(t, issues("OPEN"), []map[string]any{ghPR(3, "11-form", "MERGED")}, true)
	g.afterClose(issues("CLOSED"))
	// Autopilot's own look is an hour apart: a step now is the close's.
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
		time.Sleep(20 * time.Millisecond) //nolint:forbidigo // polls inside a deadline loop
	}

	if status, body := f.closeTicket(c, repo, "10", "11"); status != http.StatusNoContent {
		t.Fatalf("close: status %d (%v)", status, body)
	}

	s := f.waitAutopilotSessions(c, 1)[0]
	if link, _ := s["link"].(map[string]any); link["ticket"] != "12" {
		t.Errorf("Autopilot started %v, want #12, which the close unblocked", s)
	}
}
