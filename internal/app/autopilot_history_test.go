package app_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

// Autopilot's action history (#112): every action per Feature, kept in
// state.json so the Loop view (#114) can draw it after a restart.

// autopilotFeatures returns GET /api/autopilot?project=… as its Features.
func (f *fh) autopilotFeatures(c *http.Client, project string) []map[string]any {
	f.t.Helper()
	resp, err := c.Get(f.origin() + "/api/autopilot?project=" + url.QueryEscape(project))
	if err != nil {
		f.t.Fatal(err)
	}
	if resp.StatusCode != http.StatusOK {
		f.t.Fatalf("GET /api/autopilot: status %d", resp.StatusCode)
	}
	return objects(f.t, decodeObject(f.t, readBody(f.t, resp)), "features")
}

// eventsOf returns the events of Feature id, each cut down to keys.
func eventsOf(t *testing.T, features []map[string]any, id string, keys ...string) []map[string]any {
	t.Helper()
	for _, feat := range features {
		if feat["feature"] != id {
			continue
		}
		var out []map[string]any
		for _, a := range objects(t, feat, "events") {
			cut := map[string]any{}
			for _, k := range keys {
				if v, ok := a[k]; ok {
					cut[k] = v
				}
			}
			out = append(out, cut)
		}
		return out
	}
	t.Fatalf("no Feature %s in %v", id, features)
	return nil
}

// waitEvents waits until Feature id has n events. The wait budget is for
// each next event, not for all n: a chain of Agent turns and classifier
// calls on a busy machine takes longer than one budget without any step
// hanging (#266).
func (f *fh) waitEvents(c *http.Client, project, id string, n int) []map[string]any {
	f.t.Helper()
	deadline := time.Now().Add(waitBudget)
	var features []map[string]any
	seen := 0
	for time.Now().Before(deadline) {
		features = f.autopilotFeatures(c, project)
		for _, feat := range features {
			if feat["feature"] != id {
				continue
			}
			raw, _ := feat["events"].([]any)
			if len(raw) >= n {
				return features
			}
			if len(raw) > seen {
				seen, deadline = len(raw), time.Now().Add(waitBudget)
			}
		}
		time.Sleep(20 * time.Millisecond) //nolint:forbidigo // polls inside a deadline loop
	}
	// The events name who classified a turn (by); the classifier's record
	// has the error behind an unsure verdict, and the board's Note has
	// gh's error when Autopilot couldn't read the tracker.
	f.t.Fatalf("Feature %s never had %d events: %v\nclassifier calls:\n%s\nboard note: %v",
		id, n, features, f.classifierCalls(), f.boardNote(c, project))
	return nil
}

// boardNote is the Note of project's board, or why it couldn't be read. It
// never stops the test, so a failure message that shows it still prints.
func (f *fh) boardNote(c *http.Client, project string) string {
	resp, err := c.Get(f.origin() + "/api/board?project=" + url.QueryEscape(project))
	if err != nil {
		return err.Error()
	}
	defer func() { _ = resp.Body.Close() }() // only the decoded Note matters
	var b struct {
		Note string `json:"note"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&b); err != nil {
		return fmt.Sprintf("status %d: %v", resp.StatusCode, err)
	}
	return b.Note
}

// classifierCalls is the record of this fh's classifier calls, one JSON
// object per line, each with its verdict and its error.
func (f *fh) classifierCalls() string {
	f.t.Helper()
	raw, err := os.ReadFile(filepath.Join(f.opts.Dir, "classifier.jsonl"))
	if err != nil {
		return err.Error()
	}
	return string(raw)
}

func TestAutopilotActionsAppearInOrderAndSurviveARestart(t *testing.T) {
	t.Parallel()
	f := startAutopilotFh(t, script{"default": []any{map[string]any{"say": "Which login method?"}}}, "asking")
	c := f.authorisedClient()
	repo := twoTicketRepo(t)
	f.addProject(c, repo)
	f.setAutopilot(c, repo, true)
	id := f.waitAutopilotSessions(c, 1)[0]["id"].(string)

	keys := []string{"kind", "ticket", "skill", "session", "verdict", "reason"}
	want := []map[string]any{
		{"kind": "skill", "ticket": "01", "skill": "implement", "session": id},
		{"kind": "classified", "ticket": "01", "skill": "implement", "session": id, "verdict": "asking"},
		{"kind": "stop", "ticket": "01", "skill": "implement", "session": id, "reason": "asking"},
	}
	got := eventsOf(t, f.waitEvents(c, repo, "login", len(want)), "login", keys...)
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("events\n%v\nwant\n%v", got, want)
	}

	f.stop()
	f = startFhWith(t, f.opts)
	c = f.authorisedClient()
	if got := eventsOf(t, f.autopilotFeatures(c, repo), "login", keys...); !reflect.DeepEqual(got, want) {
		t.Errorf("after a restart\n%v\nwant\n%v", got, want)
	}
}

func TestASpecWaitingForApprovalIsOneStopPoint(t *testing.T) {
	t.Parallel()
	f := startAutopilotFh(t, script{"default": []any{map[string]any{"say": "Wrote the tickets."}}}, "asking")
	c := f.authorisedClient()
	repo := realPath(t, newRepo(t, t.TempDir(), "shop"))
	scratch(t, repo, "search/spec.md", "# Search\n\n**Roadmap:** now\n\n**Status:** needs-triage\n")
	f.addProject(c, repo)
	f.setAutopilot(c, repo, true)
	time.Sleep(300 * time.Millisecond) //nolint:forbidigo // #533: Autopilot looks every 50 ms; the stop is recorded once

	keys := []string{"kind", "skill", "reason"}
	want := []map[string]any{{"kind": "stop", "skill": "to-tickets", "reason": "spec-approval"}}
	if got := eventsOf(t, f.waitEvents(c, repo, "search", 1), "search", keys...); !reflect.DeepEqual(got, want) {
		t.Fatalf("events\n%v\nwant\n%v", got, want)
	}

	scratch(t, repo, "search/spec.md", "# Search\n\n**Roadmap:** now\n\n**Status:** ready-for-agent\n")
	want = append(want, map[string]any{"kind": "skill", "skill": "to-tickets"})
	if got := eventsOf(t, f.waitEvents(c, repo, "search", 2), "search", keys...); !reflect.DeepEqual(got[:2], want) {
		t.Errorf("events after the approval\n%v\nwant them to start with\n%v", got, want)
	}
	// Let the to-tickets turn end, so the Session no longer writes to
	// fh's folder when the test removes it (macOS CI failed on that).
	f.waitTurnEnded(c, f.waitAutopilotSessions(c, 1)[0]["id"].(string))
}

func TestAReviewedTicketWaitsForTheMergeAsOneStopPoint(t *testing.T) {
	t.Parallel()
	calls, _, setPRs := fakeGhLogged(t, []ghIssue{
		{Number: 10, Title: "Login", State: "OPEN", Labels: []string{"roadmap:now", "ready-for-agent"}, SubIssues: []int{11}},
		{Number: 11, Title: "Form", State: "OPEN", Labels: []string{"ready-for-agent"}, Parent: 10},
	}, nil, true)
	// The implement turn holds until the PR is set, as when the skill opens it.
	gate, openGate := turnGate(t)
	f := startAutopilotFh(t, script{"default": []any{map[string]any{"waitFile": gate}, map[string]any{"say": "Opened PR #5."}}}, "done")
	c := f.authorisedClient()
	repo := githubRepo(t)
	f.addProject(c, repo)
	f.setAutopilot(c, repo, true)
	s := f.waitAutopilotSessions(c, 1)[0]
	// The implement skill opens the Ticket's PR during its turn.
	setPRs([]map[string]any{{"number": 5, "headRefName": s["title"], "state": "OPEN"}})
	openGate()

	keys := []string{"kind", "ticket", "skill", "verdict", "reason"}
	want := []map[string]any{
		{"kind": "skill", "ticket": "11", "skill": "implement"},
		{"kind": "classified", "ticket": "11", "skill": "implement", "verdict": "done"},
		{"kind": "skill", "ticket": "11", "skill": "code-review"},
		{"kind": "classified", "ticket": "11", "skill": "code-review", "verdict": "done"},
		{"kind": "stop", "ticket": "11", "skill": "code-review", "reason": "merge"},
	}
	f.waitEvents(c, repo, "10", len(want))
	// Two more looks add no second merge stop.
	f.waitLooks(c, repo, calls, 2)
	if got := eventsOf(t, f.autopilotFeatures(c, repo), "10", keys...); !reflect.DeepEqual(got, want) {
		t.Errorf("events\n%v\nwant\n%v", got, want)
	}
}

func TestAStartThatFailsIsOneEventWhileAutopilotRetries(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	writeConfig(t, dir, "[agents.claude]\ncommand = [\""+filepath.Join(dir, "no-such-agent")+"\"]\n")
	opts := appOptions(dir)
	opts.AutopilotInterval = 50 * time.Millisecond
	f := startFhWith(t, opts)
	c := f.authorisedClient()
	repo := twoTicketRepo(t)
	f.addProject(c, repo)
	f.setAutopilot(c, repo, true)
	time.Sleep(300 * time.Millisecond) //nolint:forbidigo // #533: Autopilot retries every 50 ms

	features := f.waitEvents(c, repo, "login", 2)
	// Each Ticket's start fails, once each however often Autopilot retries.
	want := []map[string]any{
		{"kind": "failed", "ticket": "01", "skill": "implement"},
		{"kind": "failed", "ticket": "02", "skill": "implement"},
	}
	if got := eventsOf(t, features, "login", "kind", "ticket", "skill"); !reflect.DeepEqual(got, want) {
		t.Fatalf("events\n%v\nwant\n%v", got, want)
	}
	if e := eventsOf(t, features, "login", "error")[0]["error"]; !strings.Contains(fmt.Sprint(e), "can't start") {
		t.Errorf("error %q, want why the start failed", e)
	}
}

func TestAReviewThatEndedStuckIsNoMergeWaitOnceItsSessionIsClosed(t *testing.T) {
	t.Parallel()
	_, _, setPRs := fakeGhLogged(t, []ghIssue{
		{Number: 10, Title: "Login", State: "OPEN", Labels: []string{"roadmap:now", "ready-for-agent"}, SubIssues: []int{11}},
		{Number: 11, Title: "Form", State: "OPEN", Labels: []string{"ready-for-agent"}, Parent: 10},
	}, nil, true)
	// implement ends done, code-review ends stuck.
	// The implement turn holds until the PR is set, as when the skill opens it.
	gate, openGate := turnGate(t)
	f := startAutopilotFh(t, script{"default": []any{map[string]any{"waitFile": gate}, map[string]any{"say": "Opened PR #5."}}}, "done", "stuck")
	c := f.authorisedClient()
	repo := githubRepo(t)
	f.addProject(c, repo)
	f.setAutopilot(c, repo, true)
	s := f.waitAutopilotSessions(c, 1)[0]
	id := s["id"].(string)
	setPRs([]map[string]any{{"number": 5, "headRefName": s["title"], "state": "OPEN"}})
	openGate()
	f.waitEvents(c, repo, "10", 5) // …, skill code-review, classified stuck, stop stuck

	// The user takes the stuck review over: the Project is free again, but
	// the PR doesn't wait for a merge, as no review ended done.
	if status, body := f.post(c, "/api/sessions/"+id+"/close", map[string]any{"confirm": true}); status >= 300 {
		t.Fatalf("close: status %d (%v)", status, body)
	}
	time.Sleep(300 * time.Millisecond) //nolint:forbidigo // #533
	events := eventsOf(t, f.autopilotFeatures(c, repo), "10", "kind", "skill", "verdict", "reason")
	want := map[string]any{"kind": "stop", "skill": "code-review", "reason": "stuck"}
	if last := events[len(events)-1]; !reflect.DeepEqual(last, want) {
		t.Errorf("events %v, want them to end with %v", events, want)
	}
}

func TestASessionThatExitsMidTurnIsOneExitedStop(t *testing.T) {
	t.Parallel()
	f := startAutopilotFh(t, script{"default": []any{map[string]any{"exit": 3}}}, "done")
	c := f.authorisedClient()
	repo := twoTicketRepo(t)
	f.addProject(c, repo)
	f.setAutopilot(c, repo, true)
	id := f.waitAutopilotSessions(c, 1)[0]["id"].(string)
	f.waitAutopilotState(c, id, "exited")

	// No turn end comes, so the history says the Feature waits for the user.
	keys := []string{"kind", "ticket", "skill", "session", "reason"}
	want := []map[string]any{
		{"kind": "skill", "ticket": "01", "skill": "implement", "session": id},
		{"kind": "stop", "ticket": "01", "skill": "implement", "session": id, "reason": "exited"},
	}
	f.waitEvents(c, repo, "login", len(want))
	time.Sleep(300 * time.Millisecond) //nolint:forbidigo // #533: more looks add no second exited stop
	if got := eventsOf(t, f.autopilotFeatures(c, repo), "login", keys...); !reflect.DeepEqual(got, want) {
		t.Errorf("events\n%v\nwant\n%v", got, want)
	}
}
