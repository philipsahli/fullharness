package app_test

import (
	"net/http"
	"testing"

	"github.com/philipsahli/fullharness/internal/autopilot"
)

// A Feature's next skill goes to its own Autopilot Session in the Feature's
// Worktree while that Session is idle (#362): a new one can't start there,
// since a Worktree has one live Session at most.

// ranToTickets starts fh with Spec #10 approved and in Now, and waits until
// its to-tickets turn ended done. It returns that turn's Session. fh looks
// by itself only once an hour, so the test runs the looks.
func ranToTickets(t *testing.T, s script) (f *fh, c *http.Client, repo, id string) {
	t.Helper()
	newFakeGh(t, []ghIssue{
		{Number: 10, Title: "Login", State: "OPEN", Labels: []string{"roadmap:now", "ready-for-agent"}},
	}, nil, true)
	f = startSlowAutopilotFh(t, s, "done")
	c = f.authorisedClient()
	repo = githubOriginRepo(t)
	f.addProject(c, repo)
	f.setAutopilot(c, repo, true)
	id, _ = f.waitSessionOf(c, "10")["id"].(string)
	f.waitVerdict(c, repo, "10", "to-tickets", 1)
	return f, c, repo, id
}

// shipLogin closes Spec #10 and its one Ticket, so the Feature's next skill
// is its retro.
func shipLogin(t *testing.T) {
	t.Helper()
	setIssues(t, []ghIssue{
		{Number: 10, Title: "Login", State: "CLOSED", Labels: []string{"roadmap:now", "ready-for-agent"}, SubIssues: []int{11}},
		{Number: 11, Title: "Form", State: "CLOSED", Parent: 10},
	})
}

// waitRetro runs a look at repo and returns the Session the retro of
// Feature 10 went to, as its history names it: the look the to-tickets
// verdict caused may have started it already.
func (f *fh) waitRetro(c *http.Client, repo string) string {
	f.t.Helper()
	f.look(repo)
	for _, e := range historyOf(f.t, f.autopilotFeatures(c, repo), "10") {
		if e["kind"] == "skill" && e["skill"] == "retro" {
			id, _ := e["session"].(string)
			return id
		}
	}
	f.t.Fatalf("no retro started; history %v", historyOf(f.t, f.autopilotFeatures(c, repo), "10"))
	return ""
}

func TestAFeaturesNextSkillGoesToItsIdleSession(t *testing.T) {
	t.Parallel()
	f, c, repo, id := ranToTickets(t, script{"default": []any{map[string]any{"say": "Done."}}})
	shipLogin(t)

	if got := f.waitRetro(c, repo); got != id {
		t.Errorf("the retro went to Session %s, want the to-tickets Session %s", got, id)
	}

	if got := f.waitPrompts(c, id, 2); firstLine(got[1]) != "/retro #10" {
		t.Errorf("second prompt %q, want the retro of Spec #10", got[1])
	}
	// The turn's end counts for the retro, so the Feature is done.
	f.waitVerdict(c, repo, "10", "retro", 1)
	if st := lookStatus(t, f.settle(repo), "10"); st.Kind != autopilot.StatusDone {
		t.Errorf("Autopilot status %+v after the retro, want done", st)
	}
	if n := len(f.autopilotSessions(c)); n != 1 {
		t.Errorf("Autopilot Sessions = %d, want the one that ran to-tickets", n)
	}
}

func TestAFeaturesNextSkillStartsANewSessionOnceItsSessionExited(t *testing.T) {
	t.Parallel()
	exit, openExit := turnGate(t)
	f, c, repo, id := ranToTickets(t, script{
		"prompts": map[string]any{"/to-tickets #10": []any{map[string]any{"say": "Done."}, map[string]any{"exitOnFile": exit}}},
		"default": []any{map[string]any{"say": "Done."}},
	})
	openExit()
	f.waitAutopilotState(c, id, "exited")
	shipLogin(t)

	retro := f.waitRetro(c, repo)

	if retro == id {
		t.Fatalf("the retro went to the exited Session %s, want a new one", id)
	}
	if s := f.autopilotSession(c, retro); s["worktree"] != featureWorktree(repo, "10") {
		t.Errorf("the retro runs in %v, want Feature 10's Worktree %s", s["worktree"], featureWorktree(repo, "10"))
	}
	if got := f.waitPrompts(c, retro, 1); firstLine(got[0]) != "/retro #10" {
		t.Errorf("prompt %q, want the retro of Spec #10", got[0])
	}
	f.waitTurnEnded(c, retro)
}

func TestASessionTheUserStartedInTheFeaturesWorktreeGetsNoSkill(t *testing.T) {
	t.Parallel()
	f, c, repo, id := ranToTickets(t, script{"default": []any{map[string]any{"say": "Done."}}})
	if status, body := f.post(c, "/api/sessions/"+id+"/close", map[string]any{"confirm": true}); status != http.StatusNoContent {
		t.Fatalf("close: status %d (%v)", status, body)
	}
	// The user's own Session there, linked to the Feature, its turn ended.
	tab := f.connectTab(c)
	mine := f.startSession(c, map[string]any{"project": repo, "worktree": featureWorktree(repo, "10"), "agent": "claude",
		"prompt": "look around", "link": map[string]any{"feature": "10"}})
	waitEnded(t, tab, mine)
	shipLogin(t)

	f.look(repo)

	// The retro was due: Autopilot tried a new Session, which the Worktree
	// refuses while the user's is live.
	if st := lookStatus(t, f.look(repo), "10"); st.Kind != autopilot.StatusFailed || st.Skill != "retro" {
		t.Errorf("Autopilot status %+v, want the retro failed to start", st)
	}
	if got := userTexts(f.transcript(c, mine)); len(got) != 1 || got[0] != "look around" {
		t.Errorf("the user's Session has prompts %q, want only the user's own", got)
	}
}
