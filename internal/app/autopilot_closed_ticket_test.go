package app_test

import (
	"slices"
	"testing"
	"time"

	"github.com/philipsahli/fullharness/internal/autopilot"
)

// A Ticket's turn ends at a question, or its Session exits mid-turn, and
// the Ticket is then closed outside that Session, for example its PR is
// merged by hand (#674). The wait was for that Ticket, so it no longer
// holds the Feature: its next Ticket starts. The left-behind Session stays
// open for the user (ADR-0013). While the Ticket is open, the Feature
// stays held.
func TestAQuestionForAClosedTicketNoLongerHoldsItsFeature(t *testing.T) {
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

				if end == "asking" {
					f.waitVerdict(c, repo, "login", "implement", 1)
				}
				f.waitsAt(repo, "login", autopilot.Reason(end))

				// Login gets a second, Startable Ticket; its first is closed
				// meanwhile, or stays open.
				if closed {
					scratch(t, repo, "login/issues/01-form.md", ticket("01", "Login form", "done", "None"))
				}
				scratch(t, repo, "login/issues/02-cookie.md", ticket("02", "Session cookie", "ready-for-agent", "None"))

				if !closed {
					f.idleLooks(repo, 3)
					if got := f.autopilotSessions(c); len(got) != 1 {
						t.Fatalf("%d Autopilot Sessions while Login's open Ticket waits for the user, want 1", len(got))
					}
					return
				}
				next := f.waitSessionOf(c, "login", id)
				if link, _ := next["link"].(map[string]any); link["ticket"] != "02" {
					t.Errorf("Autopilot went on with %v, want Ticket 02", link)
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
	f.setAutopilotTurns(c, repo, 1)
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
