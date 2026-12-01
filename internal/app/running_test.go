package app_test

import (
	"net/http"
	"testing"
)

// What is running (#386): the Sessions and Autopilot turns that a quit of
// fh would stop. GET /api/running lists them; the Quit warning shows the
// list, and the update button will (Spec #382).

// running returns GET /api/running.
func (f *fh) running(c *http.Client) map[string]any {
	f.t.Helper()
	resp, err := c.Get(f.origin() + "/api/running")
	if err != nil {
		f.t.Fatal(err)
	}
	body := readBody(f.t, resp)
	if resp.StatusCode != http.StatusOK {
		f.t.Fatalf("GET /api/running: status %d: %s", resp.StatusCode, body)
	}
	return decodeObject(f.t, body)
}

func TestAWorkingSessionIsRunningWithItsProjectAndState(t *testing.T) {
	t.Parallel()
	// The turn holds until the test has read the list, however slow the
	// machine (#220).
	gate, openGate := turnGate(t)
	f := startFhWithAgent(t, script{"default": []any{map[string]any{"waitFile": gate}, map[string]any{"say": "Done."}}})
	c, tab, id, repo := newSessionIn(t, f, "long")
	waitState(t, tab, id, "working")

	got := f.running(c)

	sessions := objects(t, got, "sessions")
	if len(sessions) != 1 {
		t.Fatalf("running Sessions %v, want the Working one", sessions)
	}
	s := sessions[0]
	if s["id"] != id || s["state"] != "working" || s["project"] != repo || s["projectName"] != "shop" || s["title"] == "" {
		t.Errorf("running Session %v, want %s, Working, in Project shop (%s), with its title", s, id, repo)
	}
	if turns := objects(t, got, "autopilot"); len(turns) != 0 {
		t.Errorf("Autopilot turns %v, want none", turns)
	}

	// A turn that ended and that nobody has looked at leaves the Session
	// Waiting, which a quit would still take away unseen.
	openGate()
	waitEnded(t, tab, id)
	if sessions := objects(t, f.running(c), "sessions"); len(sessions) != 1 || sessions[0]["state"] != "waiting" {
		t.Errorf("running Sessions %v, want the Waiting one", sessions)
	}
}

func TestAStartingSessionIsRunning(t *testing.T) {
	t.Parallel()
	// The Agent's start holds until the test has read the list, so the
	// Session is still Starting then, however slow the machine (#220).
	gate, openGate := turnGate(t)
	f := startFhWithAgent(t, script{"onStart": []any{map[string]any{"waitFile": gate}}})
	c := f.authorisedClient()
	repo := realPath(t, newRepo(t, t.TempDir(), "shop"))
	f.addProject(c, repo)
	tab := f.connectTab(c)
	id := f.startSession(c, map[string]any{"project": repo, "worktree": repo, "agent": "claude"})

	sessions := objects(t, f.running(c), "sessions")

	if len(sessions) != 1 || sessions[0]["id"] != id || sessions[0]["state"] != "starting" {
		t.Errorf("running Sessions %v, want the Starting one", sessions)
	}
	// Let the Agent start, so fh stops a ready Agent and not a held one.
	openGate()
	waitState(t, tab, id, "idle")
}

func TestAFeatureWhoseAutopilotTurnRunsIsRunning(t *testing.T) {
	t.Parallel()
	gate, openGate := turnGate(t)
	f := startAutopilotFh(t, script{"default": []any{map[string]any{"waitFile": gate}, map[string]any{"say": "Which labels?"}}}, "asking")
	c := f.authorisedClient()
	repo := realPath(t, newRepo(t, t.TempDir(), "shop"))
	scratch(t, repo, "login/spec.md", nowSpec("Login"))
	scratch(t, repo, "login/issues/01-form.md", ticket("01", "Login form", "ready-for-agent", "None"))
	f.addProject(c, repo)
	tab := f.connectTab(c)

	f.setAutopilot(c, repo, true)
	waitStatus(t, tab, "login", "running")
	got := f.running(c)

	turns := objects(t, got, "autopilot")
	if len(turns) != 1 {
		t.Fatalf("Autopilot turns %v, want the one of Feature login", turns)
	}
	turn := turns[0]
	if turn["feature"] != "login" || turn["project"] != repo || turn["projectName"] != "shop" || turn["skill"] != "implement" || turn["ticket"] != "01" || turn["title"] != "Login" {
		t.Errorf("Autopilot turn %v, want /implement on Ticket 01 of Feature login (Login) in Project shop", turn)
	}
	// The turn's Session is a running Session like any other.
	if sessions := objects(t, got, "sessions"); len(sessions) != 1 || sessions[0]["projectName"] != "shop" {
		t.Errorf("running Sessions %v, want the Autopilot turn's Session", sessions)
	}

	// At a Stop point no turn runs any more.
	openGate()
	waitStatus(t, tab, "login", "waiting")
	if turns := objects(t, f.running(c), "autopilot"); len(turns) != 0 {
		t.Errorf("Autopilot turns %v once the turn ended, want none", turns)
	}
}

func TestIdleAndExitedSessionsAreNotRunning(t *testing.T) {
	t.Parallel()
	f := startFhWithAgent(t, script{"default": []any{map[string]any{"exit": 3}}})
	c, tab, id, _ := newSessionIn(t, f, "") // Idle

	if got := f.running(c); len(objects(t, got, "sessions")) != 0 || len(objects(t, got, "autopilot")) != 0 {
		t.Errorf("running %v with only an Idle Session, want nothing", got)
	}

	f.post(c, "/api/sessions/"+id+"/prompt", map[string]string{"text": "boom"})
	waitState(t, tab, id, "exited")
	if got := f.running(c); len(objects(t, got, "sessions")) != 0 {
		t.Errorf("running %v with only an Exited Session, want nothing", got)
	}
}
