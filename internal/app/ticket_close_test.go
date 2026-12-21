package app_test

import (
	"net/http"
	"testing"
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
