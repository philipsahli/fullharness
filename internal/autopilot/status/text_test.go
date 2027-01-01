package status_test

import (
	"encoding/json"
	"testing"

	"github.com/philipsahli/fullharness/internal/autopilot/status"
)

// The badge's words, as the mockup and the UI's visual baselines show
// them (ADR 0013). The UI draws Status.Text and Why.Text from the
// snapshot, and `fh status` prints them, so these strings are the one
// source both read.
func TestEachStatusReadsAsTheBadgeShowsIt(t *testing.T) {
	for _, tc := range []struct {
		s    status.Status
		want string
	}{
		{status.Status{Kind: status.Running, Skill: "implement", Ticket: "4"}, "Running /implement · #4"},
		{status.Status{Kind: status.Running, Skill: "write-a-spec"}, "Running /write-a-spec"},
		{status.Status{Kind: status.Waiting, Reason: status.Permission, Tool: "Edit web/src/Board.tsx"}, "Waiting · allow Edit web/src/Board.tsx"},
		{status.Status{Kind: status.Waiting, Reason: status.Merge}, "Waiting · Merge"},
		{status.Status{Kind: status.Waiting, Reason: status.Changes}, "Waiting · Agent found problems"},
		{status.Status{Kind: status.Failed, Skill: "implement", Error: "no such skill"}, "Failed to start /implement"},
		{status.Status{Kind: status.Off}, "Off"},
		{status.Status{Kind: status.Off, Reason: status.NotInNow}, "Not in Now"},
		{status.Status{Kind: status.Idle, Reason: status.Updating}, "Idle · fh is updating"},
		{status.Status{Kind: status.Idle, Reason: status.ProjectBusy, Why: status.Why{Reason: status.ProjectBusy, Features: []string{"7"}}}, "Idle"},
		{status.Status{Kind: status.Done}, "Done"},
	} {
		if got := tc.s.Text(); got != tc.want {
			t.Errorf("%+v reads %q, want %q", tc.s, got, tc.want)
		}
	}
}

func TestEachIdleReasonReadsWithItsNumbers(t *testing.T) {
	for _, tc := range []struct {
		w    status.Why
		want string
	}{
		{status.Why{Reason: status.MergeWaits, PR: 12}, "PR #12 waits for your merge"},
		{status.Why{Reason: status.Blocked, Ticket: "4", Blocker: "3"}, "Ticket #4 blocked by #3"},
		{status.Why{Reason: status.NoSession, Ticket: "4"}, "#4 has a branch but no Session"},
		{status.Why{Reason: status.AgentWorktree, Ticket: "4"}, "#4's branch is in an Agent worktree"},
		{status.Why{Reason: status.ProjectBusy, Features: []string{"7"}}, "Project busy with #7"},
		{status.Why{Reason: status.ProjectBusy, Features: []string{"9", "10"}}, "Project busy with #9, #10"},
		{status.Why{Reason: status.MachineBusy}, "Machine busy"},
		{status.Why{Reason: status.NothingToStart}, "Nothing to start"},
		{status.Why{Reason: status.AllTicketsClosed}, "All Tickets closed: close the Spec"},
	} {
		if got := tc.w.Text(); got != tc.want {
			t.Errorf("%+v reads %q, want %q", tc.w, got, tc.want)
		}
	}
}

// The snapshot and the autopilot event carry the words, so the UI keeps
// no copy of its own.
func TestAStatusCarriesItsWordsInItsJSON(t *testing.T) {
	why := status.Why{Reason: status.Blocked, Ticket: "4", Blocker: "3"}
	raw, err := json.Marshal(status.Status{Kind: status.Idle, Reason: status.Blocked, Why: why, Reasons: []status.Why{why}})
	if err != nil {
		t.Fatal(err)
	}
	var got struct {
		Text       string `json:"text"`
		ReasonText string `json:"reasonText"`
		Why        struct {
			Text string `json:"text"`
		} `json:"why"`
		Reasons []struct {
			Text string `json:"text"`
		} `json:"reasons"`
	}
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatal(err)
	}
	if got.Text != "Idle" || got.ReasonText != "A Ticket is blocked" || got.Why.Text != "Ticket #4 blocked by #3" ||
		len(got.Reasons) != 1 || got.Reasons[0].Text != "Ticket #4 blocked by #3" {
		t.Errorf("JSON %s, want the badge's, the reason's and each Why's text", raw)
	}
}
