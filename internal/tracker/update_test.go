package tracker

import (
	"testing"
	"time"
)

func TestAnUpdatedPRWaitsUntilItsNewChecksFinish(t *testing.T) {
	t.Parallel()
	at := time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)
	u := branchUpdate{head: "old", at: at}
	passed := []Check{{Status: "COMPLETED", Conclusion: "SUCCESS"}}
	running := []Check{{Status: "IN_PROGRESS"}}
	failed := []Check{{Status: "COMPLETED", Conclusion: "FAILURE"}}
	for name, tc := range map[string]struct {
		pr    PR
		after time.Duration
		want  bool
	}{
		"GitHub still shows the old head":        {PR{State: "OPEN", HeadRefOid: "old", Checks: passed, MergeStateStatus: "BEHIND"}, time.Second, true},
		"the old head long after: nothing moved": {PR{State: "OPEN", HeadRefOid: "old", Checks: passed, MergeStateStatus: "BEHIND"}, updateSettle, false},
		"new head, checks not there yet":         {PR{State: "OPEN", HeadRefOid: "new"}, time.Second, true},
		"new head, no checks long after":         {PR{State: "OPEN", HeadRefOid: "new"}, updateSettle, false},
		"new head, checks running":               {PR{State: "OPEN", HeadRefOid: "new", Checks: running}, time.Hour, true},
		"new head, checks passed":                {PR{State: "OPEN", HeadRefOid: "new", Checks: passed}, time.Second, false},
		"new head, a check failed":               {PR{State: "OPEN", HeadRefOid: "new", Checks: failed}, time.Second, false},
		"merged meanwhile":                       {PR{State: "MERGED", HeadRefOid: "new", Checks: running}, time.Second, false},
		"turned into a Draft, checks running":    {PR{State: "OPEN", IsDraft: true, HeadRefOid: "new", Checks: running}, time.Second, false},
	} {
		if got := u.running(tc.pr, at.Add(tc.after)); got != tc.want {
			t.Errorf("%s: running = %v, want %v", name, got, tc.want)
		}
	}
}

func TestStampMarksAnUpdatedPRAndForgetsItOnceItsChecksPassed(t *testing.T) {
	t.Parallel()
	at := time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)
	b := &branchUpdates{of: map[prKey]branchUpdate{}}
	b.mark("/repo", 5, "old", at)

	prs := []PR{
		{Number: 5, State: "OPEN", HeadRefOid: "new", Checks: []Check{{Status: "IN_PROGRESS"}}},
		{Number: 6, State: "OPEN", HeadRefOid: "old", Checks: []Check{{Status: "IN_PROGRESS"}}},
	}
	b.stamp("/repo", prs, at.Add(time.Second))
	if got := prs[0].Record().Merge; got != MergeUpdated {
		t.Errorf("PR #5 reads %q, want %q while its new checks run", got, MergeUpdated)
	}
	if prs[1].Updated {
		t.Error("PR #6 reads as Updated, but fh never updated it")
	}

	// The checks passed: Merge is back. A later run of checks on the same
	// PR is not the update's any more.
	green := []PR{{Number: 5, State: "OPEN", HeadRefOid: "new", Checks: []Check{{Status: "COMPLETED", Conclusion: "SUCCESS"}}}}
	b.stamp("/repo", green, at.Add(time.Minute))
	if got := green[0].Record().Merge; got != "" {
		t.Errorf("PR #5 reads %q once its checks passed, want Merge back", got)
	}
	again := []PR{{Number: 5, State: "OPEN", HeadRefOid: "newer", Checks: []Check{{Status: "IN_PROGRESS"}}}}
	b.stamp("/repo", again, at.Add(2*time.Minute))
	if again[0].Updated {
		t.Error("PR #5 reads as Updated for checks that a later push started")
	}
}

func TestOnlyAnOpenPRReadsAsBehind(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		pr   PR
		want string
	}{
		"Open and BEHIND":        {PR{State: "OPEN", MergeStateStatus: "BEHIND"}, MergeBehind},
		"Open and CLEAN":         {PR{State: "OPEN", MergeStateStatus: "CLEAN"}, ""},
		"Open, GitHub not sure":  {PR{State: "OPEN", MergeStateStatus: "UNKNOWN"}, ""},
		"a Draft that is BEHIND": {PR{State: "OPEN", IsDraft: true, MergeStateStatus: "BEHIND"}, ""},
		"Merged":                 {PR{State: "MERGED", MergeStateStatus: "BEHIND"}, ""},
	} {
		if got := tc.pr.Record().Merge; got != tc.want {
			t.Errorf("%s: merge = %q, want %q", name, got, tc.want)
		}
	}
}
