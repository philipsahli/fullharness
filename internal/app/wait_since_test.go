package app_test

import (
	"net/http"
	"net/url"
	"testing"
	"time"

	"github.com/coder/websocket"
)

// A wait keeps its start (#710): each wait for the user, a Permission
// request, a Stop point, an idle Feature whose PR waits for the merge and
// each of the Inbox's PR items, carries waitingSince. fh keeps it in
// state.json, so "waited 3h" stays right across a restart, and a status
// change that doesn't end the wait keeps it.

// waitingSince is the waitingSince of an Autopilot status, a PR item or an
// Inbox item; the test fails without one.
func waitingSince(t *testing.T, item map[string]any) time.Time {
	t.Helper()
	raw, _ := item["waitingSince"].(string)
	at, err := time.Parse(time.RFC3339Nano, raw)
	if err != nil {
		t.Fatalf("%v has no waitingSince: %v", item, err)
	}
	return at
}

func TestAStopPointKeepsItsWaitingSinceAcrossARestart(t *testing.T) {
	t.Parallel()
	opts := autopilotOptions(t, t.TempDir(), script{"default": []any{map[string]any{"say": "ok"}}}, verdicts(t, "asking"))
	f := startFhWith(t, opts)
	c := f.authorisedClient()
	repo := specsInNow(t) // login and search wait at Approve spec
	f.addProject(c, repo)
	tab := f.connectTab(c)
	f.setAutopilot(c, repo, true)
	before := waitStatus(t, tab, "login", "waiting")
	if before["reason"] != "spec-approval" {
		t.Fatalf("login %v, want waiting at Approve spec", before)
	}
	since := waitingSince(t, before)
	if got := waitingSince(t, statusIn(t, f.state(c), "autopilot", "login")); !got.Equal(since) {
		t.Errorf("/api/state has login waiting since %v, the autopilot event %v", got, since)
	}
	f.stop()

	f = startFhWith(t, opts)
	c = f.authorisedClient()
	if got := waitingSince(t, f.waitStateStatus(c, "login", "waiting")); !got.Equal(since) {
		t.Errorf("after the restart /api/state has login waiting since %v, want %v as before", got, since)
	}
}

// waitStateStatus waits until /api/state gives Feature id the Autopilot
// status kind, and returns it. Right after a start the first statuses may
// be worked out before a tab could connect, so no event is sure to come.
func (f *fh) waitStateStatus(c *http.Client, id, kind string) map[string]any {
	f.t.Helper()
	for deadline := time.Now().Add(waitBudget); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) { //nolint:forbidigo // polls inside a deadline loop
		if s := statusIn(f.t, f.state(c), "autopilot", id); s != nil && s["kind"] == kind {
			return s
		}
	}
	f.t.Fatalf("Feature %s never became %s in /api/state", id, kind)
	return nil
}

func TestAMergeItemKeepsItsWaitingSinceAcrossARestart(t *testing.T) {
	t.Parallel()
	f, c, _, _ := itemFh(t, mergeablePR())
	since := waitingSince(t, f.waitPRItems(c, 5, 6)[5])
	f.stop()

	f = startFhWith(t, f.opts)
	c = f.authorisedClient()
	if got := waitingSince(t, f.waitPRItems(c, 5, 6)[5]); !got.Equal(since) {
		t.Errorf("after the restart PR #5's item waits since %v, want %v as before", got, since)
	}
}

// waitReasons reads events from tab until an "autopilot" event gives
// Feature id an idle status with n idle reasons, and returns it.
func waitReasons(t *testing.T, tab *websocket.Conn, id string, n int) map[string]any {
	t.Helper()
	deadline := time.Now().Add(waitBudget)
	for time.Now().Before(deadline) {
		ev := nextEvent(t, tab, time.Until(deadline))
		if ev == nil {
			break
		}
		if ev["type"] != "autopilot" {
			continue
		}
		if s := statusIn(t, ev, "statuses", id); s != nil && s["kind"] == "idle" {
			if reasons, _ := s["reasons"].([]any); len(reasons) == n {
				return s
			}
		}
	}
	t.Fatalf("Feature %s never became idle with %d reasons", id, n)
	return nil
}

// Spec #10 in Now has two green PRs opened by hand: idle, PR #5 waits for
// the merge, and so does PR #6. PR #6's check fails: the status changes,
// its first idle reason doesn't, so the wait goes on.
func TestAStatusChangeThatDoesntEndTheWaitKeepsWaitingSince(t *testing.T) {
	t.Parallel()
	repo := githubRepo(t)
	issues := append([]ghIssue(nil), itemIssues...)
	issues[0].Labels = []string{"roadmap:now", "ready-for-agent"}
	g := newFakeGh(t, issues, []map[string]any{mergeablePR(), alwaysGreenPR()}, true)
	f := startSlowAutopilotFh(t, script{"default": []any{map[string]any{"say": "ok"}}}, "done")
	c := f.authorisedClient()
	f.addProject(c, repo)
	tab := f.connectTab(c)
	f.setAutopilot(c, repo, true)
	before := waitReasons(t, tab, "10", 2)
	if why, _ := before["why"].(map[string]any); before["reason"] != "merge-waits" || why["pr"] != float64(5) {
		t.Fatalf("Spec #10 %v, want idle because PR #5 waits for the merge", before)
	}

	red := alwaysGreenPR()
	red["statusCheckRollup"] = []map[string]any{namedCheck("ubuntu", "COMPLETED", "FAILURE")}
	g.setPRs([]map[string]any{mergeablePR(), red})
	get(t, c, f.origin()+"/api/board?refresh=1&project="+url.QueryEscape(repo))

	after := waitReasons(t, tab, "10", 1)
	if after["since"] == before["since"] {
		t.Errorf("since stayed %v: the status didn't change", after["since"])
	}
	if got, want := waitingSince(t, after), waitingSince(t, before); !got.Equal(want) {
		t.Errorf("PR #5 waits since %v after PR #6 failed, want %v as before", got, want)
	}
}

// The Inbox item and the Autopilot status of a Permission request wait
// since the request was made.
func TestAPermissionRequestWaitsSinceItWasMade(t *testing.T) {
	t.Parallel()
	f := startAutopilotFh(t, script{"default": []any{
		map[string]any{"permission": map[string]any{"id": "p1", "title": "Edit internal/app/merge_test.go", "kind": "edit"}},
		map[string]any{"say": "Opened a PR."},
	}}, "done")
	c := f.authorisedClient()
	repo := twoTicketRepo(t)
	f.addProject(c, repo)
	tab := f.connectTab(c)   // follows the Autopilot status
	inbox := f.connectTab(c) // follows the Inbox: no order between the two events
	f.setAutopilot(c, repo, true)

	var item map[string]any
	for deadline := time.Now().Add(waitBudget); item == nil && time.Now().Before(deadline); {
		ev := nextEvent(t, inbox, time.Until(deadline))
		if ev == nil {
			break
		}
		if list, _ := ev["inbox"].([]any); ev["type"] == "inbox" && len(list) > 0 {
			item, _ = list[0].(map[string]any)
		}
	}
	if item == nil {
		t.Fatal("no inbox event with the request")
	}
	raw, _ := item["createdAt"].(string)
	created, err := time.Parse(time.RFC3339Nano, raw)
	if err != nil {
		t.Fatal(err)
	}
	if got := waitingSince(t, item); !got.Equal(created) {
		t.Errorf("Inbox item waits since %v, want since it was made, %v", got, created)
	}
	st := waitStatus(t, tab, "login", "waiting")
	if got := waitingSince(t, st); st["reason"] != "permission" || !got.Equal(created) {
		t.Errorf("login %v, want waiting on the permission since %v", st, created)
	}
	if got := waitingSince(t, objects(t, f.state(c), "inbox")[0]); !got.Equal(created) {
		t.Errorf("/api/state's Inbox item waits since %v, want %v", got, created)
	}
}
