package app_test

import (
	"net/http"
	"testing"
	"time"

	"github.com/philipsahli/fullharness/internal/autopilot"
)

// A Stop point holds only its Feature (#351, ADR 0020), end to end with the
// fake gh and the fake Agent: Login's turn ends at a question, Search
// starts, and Login goes on once the user answered. Autopilot looks once an
// hour here, so each start comes from the end of a turn.

// twoSpecsInNow is Spec #10 with Startable Tickets #11 and #12, and Spec
// #20 with #21, both in Now.
var twoSpecsInNow = []ghIssue{
	{Number: 10, Title: "Login", State: "OPEN", Labels: []string{"roadmap:now", "ready-for-agent"}, SubIssues: []int{11, 12}},
	{Number: 11, Title: "Form", State: "OPEN", Labels: []string{"ready-for-agent"}, Parent: 10},
	{Number: 12, Title: "Cookie", State: "OPEN", Labels: []string{"ready-for-agent"}, Parent: 10},
	{Number: 20, Title: "Search", State: "OPEN", Labels: []string{"roadmap:now", "ready-for-agent"}, SubIssues: []int{21}},
	{Number: 21, Title: "Box", State: "OPEN", Labels: []string{"ready-for-agent"}, Parent: 20},
}

func TestAQuestionHoldsItsFeatureUntilTheUserAnswersWhileAnotherFeatureRuns(t *testing.T) {
	t.Parallel()
	// Verdicts in the order the turns end: #11's question, the user's
	// answer to it, then #21.
	opts := autopilotOptions(t, t.TempDir(), script{"default": []any{map[string]any{"waitFile": worktreeGate}, map[string]any{"say": "Which login method?"}}},
		verdicts(t, "asking", "done"))
	opts.AutopilotInterval = time.Hour
	f := startFhWith(t, opts)
	c := f.authorisedClient()
	repo := githubOriginRepo(t)
	fakeGh(t, twoSpecsInNow, nil, true)
	f.addProject(c, repo)
	f.setAutopilotTurns(c, repo, 1)

	login := f.waitAutopilotSessions(c, 1)[0]
	if link, _ := login["link"].(map[string]any); link["ticket"] != "11" {
		t.Fatalf("Autopilot started %v first, want #11", link)
	}
	id := login["id"].(string)
	openWorktreeGate(t, login)

	// The question frees the turn slot: Search starts at once.
	search := f.waitSessionOf(c, "20", id)
	l := f.look(repo)
	if len(l.Did) != 0 {
		t.Errorf("a look while #21 runs did %+v, want nothing: #12 waits for the answer", l.Did)
	}
	if st := lookStatus(t, l, "10"); st.Kind != autopilot.StatusWaiting || st.Reason != autopilot.ReasonAsking || st.Session != id {
		t.Errorf("Login %+v, want waiting at its question in Session %s", st, id)
	}
	if st := lookStatus(t, l, "20"); st.Kind != autopilot.StatusRunning {
		t.Errorf("Search %+v, want running", st)
	}

	// The user answers and that turn ends done; #12 waits for Search's
	// turn only now, and starts once it ends.
	if status, body := f.post(c, "/api/sessions/"+id+"/prompt", map[string]string{"text": "With a passkey."}); status >= 300 {
		t.Fatalf("answer: status %d (%v)", status, body)
	}
	f.waitVerdict(c, repo, "10", "implement", 2)
	if st := lookStatus(t, f.look(repo), "10"); st.Kind != autopilot.StatusIdle || st.Reason != autopilot.ReasonProjectBusy {
		t.Errorf("Login %+v after the answer, want idle, Project busy with Search", st)
	}
	openWorktreeGate(t, search)
	next := f.waitSessionOf(c, "10", id)
	if link, _ := next["link"].(map[string]any); link["ticket"] != "12" {
		t.Errorf("Login went on with %v, want #12", link)
	}
	openWorktreeGate(t, next)
}

// Two Features each wait at a question with another branch nobody is on:
// Autopilot resumes neither, so the Inbox shows both. Search got its turn
// although Login waited already.
func TestEveryHeldFeaturesBranchWithNoSessionGetsItsItem(t *testing.T) {
	t.Parallel()
	f := startAutopilotFh(t, script{"default": []any{map[string]any{"say": "Which colour?"}}}, "asking")
	c := f.authorisedClient()
	repo := realPath(t, newRepo(t, t.TempDir(), "shop"))
	for feature, branches := range map[string][2]string{"login": {"01-form", "02-cookie"}, "search": {"01-box", "02-list"}} {
		scratch(t, repo, feature+"/spec.md", nowSpec(feature))
		for i, b := range branches {
			n := []string{"01", "02"}[i]
			scratch(t, repo, feature+"/issues/"+b+".md", ticket(n, b, "ready-for-agent", "None"))
			leftoverBranch(t, repo, b, "main")
		}
	}
	f.addProject(c, repo)
	f.setAutopilot(c, repo, true)

	waitItems(f, c, "noSession", func(it map[string]any) string {
		feature, _ := it["feature"].(string)
		branch, _ := it["branch"].(string)
		return feature + "/" + branch
	}, []string{"login/02-cookie", "search/02-list"})
	if n := len(f.autopilotSessions(c)); n != 2 {
		t.Errorf("%d Autopilot Sessions, want one for each Feature", n)
	}

	// Resume is there for a held Feature's branch, not only its item.
	if status, body := f.resume(c, repo, "login", "02"); status != http.StatusAccepted {
		t.Errorf("resume: status %d (%v), want 202", status, body)
	}
}
