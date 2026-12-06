package app_test

import (
	"net/http"
	"reflect"
	"testing"
	"time"
)

// Rework rounds (#113, ADR-0009): a review that found problems goes back
// to the Ticket's Session to be fixed and reviewed again; after 2 Rework
// rounds, a review that still finds problems is the Stop point Stuck after
// rework.

func TestAReviewThatKeepsFindingProblemsIsStuckAfterTwoReworkRounds(t *testing.T) {
	t.Parallel()
	calls, _, setPRs := fakeGhLogged(t, []ghIssue{
		{Number: 10, Title: "Login", State: "OPEN", Labels: []string{"roadmap:now", "ready-for-agent"}, SubIssues: []int{11}},
		{Number: 11, Title: "Form", State: "OPEN", Labels: []string{"ready-for-agent"}, Parent: 10},
	}, nil, true)
	gate, openGate := turnGate(t)
	// implement ends done; then each review finds problems, and each
	// rework turn ends done.
	f := startAutopilotFh(t, script{"default": []any{map[string]any{"waitFile": gate}, map[string]any{"say": "Opened PR #5."}}},
		"done", "changes", "done", "changes", "done", "changes")
	c := f.authorisedClient()
	repo := githubRepo(t)
	f.addProject(c, repo)
	tab, _, err := f.dialWS(c, f.origin())
	if err != nil {
		t.Fatal(err)
	}
	readEvent(t, tab) // the snapshot
	f.setAutopilot(c, repo, true)
	s := f.waitAutopilotSessions(c, 1)[0]
	id := s["id"].(string)
	setPRs([]map[string]any{{"number": 5, "headRefName": s["title"], "state": "OPEN"}})
	openGate()

	keys := []string{"kind", "skill", "round", "verdict", "reason", "session"}
	want := []map[string]any{
		{"kind": "skill", "skill": "implement", "session": id},
		{"kind": "classified", "skill": "implement", "verdict": "done", "session": id},
		{"kind": "skill", "skill": "code-review", "session": id},
		{"kind": "classified", "skill": "code-review", "verdict": "changes", "session": id},
		{"kind": "skill", "skill": "rework", "round": 1.0, "session": id},
		{"kind": "classified", "skill": "rework", "round": 1.0, "verdict": "done", "session": id},
		{"kind": "skill", "skill": "code-review", "round": 1.0, "session": id},
		{"kind": "classified", "skill": "code-review", "round": 1.0, "verdict": "changes", "session": id},
		{"kind": "skill", "skill": "rework", "round": 2.0, "session": id},
		{"kind": "classified", "skill": "rework", "round": 2.0, "verdict": "done", "session": id},
		{"kind": "skill", "skill": "code-review", "round": 2.0, "session": id},
		{"kind": "classified", "skill": "code-review", "round": 2.0, "verdict": "changes", "session": id},
		{"kind": "stop", "skill": "code-review", "round": 2.0, "reason": "stuck-after-rework", "session": id},
	}
	f.waitEvents(c, repo, "10", len(want))
	// Two more looks start nothing and add no second stop.
	f.waitLooks(c, repo, calls, 2)
	if got := eventsOf(t, f.autopilotFeatures(c, repo), "10", keys...); !reflect.DeepEqual(got, want) {
		t.Fatalf("events\n%v\nwant\n%v", got, want)
	}
	turns := userTexts(f.transcript(c, id))
	if len(turns) != 6 || turns[1] != "/code-review #11" || turns[2] != reworkPrompt || turns[5] != "/code-review #11" {
		t.Errorf("turns %q, want implement, then review and rework in turn in the same Session", turns)
	}
	if n := len(f.autopilotSessions(c)); n != 1 {
		t.Errorf("%d Autopilot Sessions, want every round in the Ticket's own", n)
	}
	st := waitStatus(t, tab, "10", "waiting")
	for st["reason"] != "stuck-after-rework" && st["reason"] != nil {
		// An earlier wait can come first: only the last one counts here.
		st = waitStatus(t, tab, "10", "waiting")
	}
	if st["reason"] != "stuck-after-rework" || st["ticket"] != "11" || st["session"] != id {
		t.Errorf("Autopilot status %v, want waiting at rework on Ticket 11 with its Session", st)
	}
}

// reworkPrompt is the follow-up turn of a Rework round on Ticket #11.
const reworkPrompt = "Fix the problems the review above found in #11, then push the fixes to the PR."

func TestChangesAfterAnythingButAReviewIsAStopPoint(t *testing.T) {
	t.Parallel()
	f := startAutopilotFh(t, script{"default": []any{map[string]any{"say": "The form has problems."}}}, "changes")
	c := f.authorisedClient()
	repo := twoTicketRepo(t)
	f.addProject(c, repo)
	f.setAutopilot(c, repo, true)
	id := f.waitAutopilotSessions(c, 1)[0]["id"].(string)

	keys := []string{"kind", "ticket", "skill", "verdict", "reason"}
	want := []map[string]any{
		{"kind": "skill", "ticket": "01", "skill": "implement"},
		{"kind": "classified", "ticket": "01", "skill": "implement", "verdict": "changes"},
		{"kind": "stop", "ticket": "01", "skill": "implement", "reason": "changes"},
	}
	f.waitEvents(c, repo, "login", len(want))
	if got := eventsOf(t, f.autopilotFeatures(c, repo), "login", keys...); !reflect.DeepEqual(got, want) {
		t.Errorf("events\n%v\nwant\n%v", got, want)
	}

	// The Project stays held until the user closes the Session: only then
	// does Ticket 02 start.
	closed := time.Now().UTC()
	if status, body := f.post(c, "/api/sessions/"+id+"/close", map[string]any{"confirm": true}); status != http.StatusNoContent {
		t.Fatalf("close %s: status %d (%v)", id, status, body)
	}
	features := f.waitEvents(c, repo, "login", len(want)+1)
	next := eventsOf(t, features, "login", "kind", "ticket", "skill", "time")[len(want)]
	at, err := time.Parse(time.RFC3339Nano, next["time"].(string))
	if err != nil {
		t.Fatal(err)
	}
	if next["kind"] != "skill" || next["ticket"] != "02" || at.Before(closed) {
		t.Errorf("next event %v, want Ticket 02 started after the close at %s", next, closed.Format(time.RFC3339Nano))
	}
}

// waitLooks waits until n looks at project have ended. It triggers n+1
// looks, each past the board cache, and waits for their n+1 GitHub board
// reads (calls counts them). A look reads the board once, under the
// Project's lock, so the last read starts only after the n looks before it
// ended.
func (f *fh) waitLooks(c *http.Client, project string, calls func() int, n int) {
	f.t.Helper()
	from := calls()
	for range n + 1 {
		f.setAutopilot(c, project, true) // steps the Project, past the board cache
	}
	deadline := time.Now().Add(waitBudget)
	for calls() < from+n+1 {
		if time.Now().After(deadline) {
			f.t.Fatalf("%d board reads after %d looks, want one each", calls()-from, n+1)
		}
		time.Sleep(20 * time.Millisecond) //nolint:forbidigo // polls inside a deadline loop
	}
}
