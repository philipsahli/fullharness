package app_test

import (
	"slices"
	"testing"
	"time"
)

// A Ticket's turn ends at a question, or its Session exits mid-turn, and
// the Ticket is then closed outside that Session, for example its PR is
// merged by hand (#674). The wait was for that Ticket, so it no longer
// holds the Project: the next Feature in Now starts. The left-behind
// Session stays open for the user (ADR-0013). While the Ticket is open,
// the Project stays held as before.
func TestAQuestionForAClosedTicketNoLongerHoldsTheProject(t *testing.T) {
	t.Parallel()
	for _, end := range []string{"asking", "exited"} {
		for _, closed := range []bool{true, false} {
			name := end + "/open"
			if closed {
				name = end + "/closed"
			}
			t.Run(name, func(t *testing.T) {
				t.Parallel()
				// endStates are the Session states once Login's turn ended.
				last, verdict, endStates := map[string]any{"say": "Opened a PR. Shall I merge it?"}, end, []string{"waiting", "idle"}
				if end == "exited" {
					// The Agent exits mid-turn, so no turn end is classified.
					last, verdict, endStates = map[string]any{"exit": 3}, "done", []string{"exited"}
				}
				f := startAutopilotFh(t, script{"default": []any{last}}, verdict)
				c := f.authorisedClient()
				repo := realPath(t, newRepo(t, t.TempDir(), "shop"))
				scratch(t, repo, "login/spec.md", nowSpec("Login"))
				scratch(t, repo, "login/issues/01-form.md", ticket("01", "Login form", "ready-for-agent", "None"))
				f.addProject(c, repo)
				f.setAutopilot(c, repo, true)
				login := f.waitAutopilotSessions(c, 1)[0]
				if link, _ := login["link"].(map[string]any); link["feature"] != "login" {
					t.Fatalf("Autopilot started %v first, want login", link)
				}
				id := login["id"].(string)
				f.waitAutopilotState(c, id, endStates...)

				// Search comes into Now with a Startable Ticket; Login's
				// Ticket is closed meanwhile, or stays open.
				scratch(t, repo, "search/spec.md", nowSpec("Search"))
				scratch(t, repo, "search/issues/01-box.md", ticket("01", "Search box", "ready-for-agent", "None"))
				if closed {
					scratch(t, repo, "login/issues/01-form.md", ticket("01", "Login form", "done", "None"))
				}

				if !closed {
					time.Sleep(400 * time.Millisecond) //nolint:forbidigo // #533: Autopilot looks every 50 ms
					if got := f.autopilotSessions(c); len(got) != 1 {
						t.Fatalf("%d Autopilot Sessions while Login's open Ticket waits for the user, want 1", len(got))
					}
					return
				}
				deadline := time.Now().Add(waitBudget)
				for len(f.autopilotSessions(c)) < 2 {
					if time.Now().After(deadline) {
						t.Fatalf("Autopilot never started Search after Login's Ticket closed; Sessions %v\nhistory %v",
							f.autopilotSessions(c), f.autopilotFeatures(c, repo))
					}
					time.Sleep(20 * time.Millisecond) //nolint:forbidigo // polls inside a deadline loop
				}
				for _, s := range f.autopilotSessions(c) {
					link, _ := s["link"].(map[string]any)
					want := "search"
					if s["id"] == id {
						want = "login"
					}
					if link["feature"] != want {
						t.Errorf("Session %v linked to %v, want %s", s["id"], link, want)
					}
				}
				if !slices.ContainsFunc(f.autopilotSessions(c), func(s map[string]any) bool { return s["id"] == id }) {
					t.Error("the left-behind Session was closed; it stays open for the user")
				}
			})
		}
	}
}

// A turn that still runs holds the Project even once its Ticket is closed
// (#674): two Autopilot turns at once in one Project is worse than a short
// wait, and the turn ends on its own.
func TestARunningTurnForAClosedTicketStillHoldsTheProject(t *testing.T) {
	t.Parallel()
	gate, openGate := turnGate(t)
	f := startAutopilotFh(t, script{"default": []any{map[string]any{"waitFile": gate}, map[string]any{"say": "Opened a PR."}}}, "done")
	c := f.authorisedClient()
	repo := realPath(t, newRepo(t, t.TempDir(), "shop"))
	scratch(t, repo, "login/spec.md", nowSpec("Login"))
	scratch(t, repo, "login/issues/01-form.md", ticket("01", "Login form", "ready-for-agent", "None"))
	f.addProject(c, repo)
	f.setAutopilot(c, repo, true)
	defer openGate()
	f.waitAutopilotSessions(c, 1)

	scratch(t, repo, "search/spec.md", nowSpec("Search"))
	scratch(t, repo, "search/issues/01-box.md", ticket("01", "Search box", "ready-for-agent", "None"))
	scratch(t, repo, "login/issues/01-form.md", ticket("01", "Login form", "done", "None"))

	time.Sleep(400 * time.Millisecond) //nolint:forbidigo // #533: Autopilot looks every 50 ms
	running := f.autopilotSessions(c)
	if len(running) != 1 {
		t.Fatalf("%d Autopilot Sessions while Login's turn runs, want 1", len(running))
	}
	if st := running[0]["state"]; st != "starting" && st != "working" {
		t.Fatalf("Login's turn already ended (%v), so the check above proves nothing", st)
	}
}
