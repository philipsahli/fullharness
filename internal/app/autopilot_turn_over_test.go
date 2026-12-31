package app_test

import (
	"net/http"
	"slices"
	"testing"

	"github.com/philipsahli/fullharness/internal/autopilot"
)

// A turn that is over without a verdict, and whole-Feature turns that meet
// in one tree, end to end. Autopilot looks once an hour here, so a start
// comes from the switch, from a turn that is over, or from the test's look.

// Login's Session exits mid-turn: Search, which waited only for the
// Project's one turn, starts at once. The user reopens Login's Session,
// which sends no prompt: Login waits for the user and takes no turn. Their
// prompt there ends a turn, and Login is free again.
func TestAReopenedSessionWaitsForTheUserAndTakesNoTurn(t *testing.T) {
	t.Parallel()
	f, c, repo := gatedTurns(t, oneTicketEach, "done", map[string]any{"waitFile": worktreeGate}, map[string]any{"exit": 3})
	f.setAutopilotTurns(c, repo, 1)
	login := f.waitSessionOf(c, "10")
	id := login["id"].(string)
	openWorktreeGate(t, login)
	search := f.waitSessionOf(c, "20")

	if status, body := f.post(c, "/api/sessions/"+id+"/reopen", nil); status != http.StatusAccepted {
		t.Fatalf("reopen: status %d (%v)", status, body)
	}
	f.waitAutopilotState(c, id, "idle")

	l := f.waitsAtLook(repo, "10", autopilot.ReasonExited)
	if len(l.Turns) != 1 || l.Turns[0].Session != search["id"] {
		t.Errorf("turns %+v, want only Search's", l.Turns)
	}
	if st := snapshotStatus(t, f, c, "10"); st["kind"] != "waiting" || st["reason"] != "exited" {
		t.Errorf("Login shows %v, want waiting, exited", st)
	}
	openWorktreeGate(t, search)
}

// waitsAtLook is waitsAt, but returns the look.
func (f *fh) waitsAtLook(repo, id string, reason autopilot.Reason) autopilot.Look {
	f.t.Helper()
	l := f.settle(repo)
	if st := lookStatus(f.t, l, id); st.Kind != autopilot.StatusWaiting || st.Reason != reason {
		f.t.Fatalf("Feature %s's Autopilot status %+v, want waiting at %s", id, st, reason)
	}
	return l
}

func TestClosingARunningTurnsSessionStepsItsProjectAtOnce(t *testing.T) {
	t.Parallel()
	f, c, repo := gatedTurns(t, threeSpecsInNow, "done", untilGate...)
	f.setAutopilotTurns(c, repo, 1)
	login := f.waitSessionOf(c, "10")
	f.closeSession(c, login["id"].(string))
	// The close hands Login back, and it goes on with its Ticket #12.
	openWorktreeGate(t, f.waitSessionOf(c, "10", login["id"].(string)))
}

// approvedSpecs are Specs #10 and #20, approved and in Now with no Tickets:
// the next step of each is to-tickets, a turn of the whole Feature.
var approvedSpecs = []ghIssue{
	{Number: 10, Title: "Login", State: "OPEN", Labels: []string{"roadmap:now", "ready-for-agent"}},
	{Number: 20, Title: "Export", State: "OPEN", Labels: []string{"roadmap:now", "ready-for-agent"}},
}

// Both turns hold on a gate in their own Worktree, so they run at the same
// time and not one after the other.
func TestWholeFeatureTurnsOfTwoFeaturesOverlapEachInItsOwnWorktree(t *testing.T) {
	t.Parallel()
	f, c, repo := gatedTurns(t, approvedSpecs, "done", untilGate...)
	f.setAutopilot(c, repo, true)
	login, export := f.waitSessionOf(c, "10"), f.waitSessionOf(c, "20")
	f.waitAutopilotState(c, login["id"].(string), "working")
	f.waitAutopilotState(c, export["id"].(string), "working")

	l := f.settle(repo)
	var running []string
	for _, turn := range l.Turns {
		if turn.Step.Ticket != "" || turn.Step.Skill != "to-tickets" {
			t.Errorf("turn %+v, want to-tickets on the whole Feature", turn)
		}
		running = append(running, turn.Step.Feature)
	}
	slices.Sort(running)
	if !slices.Equal(running, []string{"10", "20"}) {
		t.Fatalf("the turns of Features %v run, want both at once", running)
	}
	for n, s := range map[string]map[string]any{"10": login, "20": export} {
		if want := featureWorktree(repo, n); s["worktree"] != want {
			t.Errorf("Feature %s runs in %v, want its own Worktree %s", n, s["worktree"], want)
		}
	}
	openWorktreeGate(t, login)
	openWorktreeGate(t, export)
}

// On local markdown the turns of whole Features share the main tree, which
// has one live Session at most. While Login's runs there, Search waits and
// says for whom, though the Project has a turn free. Once Login's Session
// is only idle there, Search fails to start until it is closed (#422).
func TestAWholeFeatureTurnWaitsWhileAnotherRunsInTheMainTree(t *testing.T) {
	t.Parallel()
	f := startSlowAutopilotFh(t, script{"default": untilGate}, "done")
	c := f.authorisedClient()
	repo := realPath(t, newRepo(t, t.TempDir(), "shop"))
	for _, id := range []string{"login", "search"} {
		scratch(t, repo, id+"/spec.md", "# "+id+"\n\n**Roadmap:** now\n\n**Status:** ready-for-agent\n")
	}
	f.addProject(c, repo)
	f.setAutopilotTurns(c, repo, 2)
	login := f.waitSessionOf(c, "login")

	l := f.settle(repo)
	st := lookStatus(t, l, "search")
	if st.Kind != autopilot.StatusIdle || st.Reason != autopilot.ReasonProjectBusy || !slices.Equal(st.Why.Features, []string{"login"}) {
		t.Errorf("search %+v, want idle, Project busy with login", st)
	}
	if shown := snapshotStatus(t, f, c, "search"); shown["kind"] == "failed" {
		t.Errorf("search shows %v, want no failed start", shown)
	}

	openWorktreeGate(t, login)
	f.waitVerdict(c, repo, "login", "to-tickets", 1)
	if st := lookStatus(t, f.settle(repo), "search"); st.Kind != autopilot.StatusFailed {
		t.Errorf("search %+v while login's Session is idle in the main tree, want failed", st)
	}
	f.closeSession(c, login["id"].(string))
	f.look(repo)
	f.waitSessionOf(c, "search")
}

// Spec #10 ran to-tickets, then lost its approval and is rejected: the
// revision goes to the Feature's own idle Session, since its Worktree
// takes no second one.
func TestARejectAfterToTicketsGoesToTheFeaturesIdleSession(t *testing.T) {
	t.Parallel()
	f, c, repo, id := ranToTickets(t, script{"default": []any{map[string]any{"say": "Done."}}})
	setIssues(t, []ghIssue{{Number: 10, Title: "Login", State: "OPEN", Labels: []string{"spec", "roadmap:now"}}})
	f.waitApproveSpec(c, repo, "10")

	if status, body := f.rejectSpec(c, repo, "10", "Name the index."); status != http.StatusNoContent {
		t.Fatalf("reject: status %d, body %v", status, body)
	}

	want := "/to-spec #10\n\nThe user rejected this Spec at Approve spec. Revise it with their note:\n\nName the index."
	if got := f.waitPrompts(c, id, 2); got[1] != want {
		t.Errorf("second prompt %q, want %q", got[1], want)
	}
	f.waitVerdict(c, repo, "10", "to-spec", 1)
}

// The control for the turns at once sends the number alone.
func TestSettingTheTurnsLeavesTheSwitchAndTheAgent(t *testing.T) {
	t.Parallel()
	f := startSlowAutopilotFh(t, script{}, "done")
	c := f.authorisedClient()
	repo := realPath(t, newRepo(t, t.TempDir(), "shop"))
	f.addProject(c, repo)
	set := func(change map[string]any) {
		t.Helper()
		change["path"] = repo
		if status, body := f.post(c, "/api/projects/autopilot", change); status != http.StatusNoContent {
			t.Fatalf("%v: status %d (%v)", change, status, body)
		}
	}
	want := func(on bool, agent string, turns float64) {
		t.Helper()
		p := objects(t, f.state(c), "projects")[0]
		if got, _ := p["agent"].(string); (p["autopilot"] == true) != on || got != agent || p["autopilotTurns"] != turns {
			t.Errorf("project %v, want Autopilot %v, Agent %q and %v turns", p, on, agent, turns)
		}
	}
	set(map[string]any{"on": true, "agent": "copilot"})
	set(map[string]any{"autopilotTurns": 3})
	want(true, "copilot", 3)
	set(map[string]any{"on": false})
	set(map[string]any{"autopilotTurns": 4})
	want(false, "copilot", 4)
	set(map[string]any{"agent": "claude"})
	want(false, "claude", 4)
}
