package app_test

import (
	"net/http"
	"testing"
)

// A permission request is a Stop point while the turn still runs (#561,
// GLOSSARY.md): the Feature's Autopilot status is waiting, with the tool
// it asks for and the Inbox item, until the user answers. It is still a
// turn that runs, so it takes one of the Project's turns.

// autopilotSessionsOf are the Sessions Autopilot started in project.
func (f *fh) autopilotSessionsOf(c *http.Client, project string) []map[string]any {
	f.t.Helper()
	var out []map[string]any
	for _, s := range f.autopilotSessions(c) {
		if s["project"] == project {
			out = append(out, s)
		}
	}
	return out
}

func TestAnAutopilotTurnAskingForPermissionIsWaitingAndStillTakesItsSlot(t *testing.T) {
	t.Parallel()
	// Each turn asks for a permission, then holds on the gate, so the test
	// sees it running after the answer before the turn ends.
	gate, openGate := turnGate(t)
	f := startAutopilotFh(t, script{"default": []any{
		map[string]any{"permission": map[string]any{"id": "p1", "title": "Edit internal/app/merge_test.go", "kind": "edit"}},
		map[string]any{"waitFile": gate},
		map[string]any{"say": "Opened a PR."},
	}}, "done")
	c := f.authorisedClient()
	// shop has one Feature with two Startable Tickets: only its running
	// turn keeps Autopilot from starting the second while the first asks.
	shop := twoTicketRepo(t)
	// notes is the witness: a Project added after shop, so each of
	// Autopilot's looks steps shop before it.
	notes := realPath(t, newRepo(t, t.TempDir(), "notes"))
	scratch(t, notes, "search/spec.md", "# Search\n\n**Roadmap:** next\n\n## Problem Statement\n...\n")
	scratch(t, notes, "search/issues/01-box.md", ticket("01", "Search box", "ready-for-agent", "None"))
	f.addProject(c, shop)
	f.addProject(c, notes)
	f.setAutopilot(c, notes, true)
	tab := f.connectTab(c)

	f.setAutopilot(c, shop, true)
	first := f.waitAutopilotSessions(c, 1)[0]
	asking := waitStatus(t, tab, "login", "waiting")
	var req map[string]any
	for _, r := range objects(t, f.state(c), "inbox") {
		if r["session"] == first["id"] {
			req = r
		}
	}
	if req == nil {
		t.Fatalf("no Inbox item for Session %v", first["id"])
	}
	if asking["reason"] != "permission" || asking["tool"] != "Edit internal/app/merge_test.go" ||
		asking["request"] != req["id"] || asking["session"] != first["id"] || asking["skill"] != "implement" {
		t.Errorf("status %v, want waiting on the permission for Edit, linked to Inbox item %v", asking, req["id"])
	}

	// The witness: Search moves into Now, and once Autopilot starts it,
	// it has looked at shop while shop's turn asked.
	scratch(t, notes, "search/spec.md", nowSpec("Search"))
	f.waitAutopilotSessions(c, 2)
	if got := f.autopilotSessionsOf(c, shop); len(got) != 1 {
		t.Fatalf("shop has %d Autopilot Sessions while its turn asks, want 1: %v", len(got), got)
	}
	if s := statusIn(t, f.state(c), "autopilot", "login"); s["kind"] != "waiting" || s["reason"] != "permission" {
		t.Errorf("login %v while the witness ran, want still waiting on the permission", s)
	}

	// Allow: the turn runs on, then ends done and the next Ticket starts.
	if status, body := f.answer(c, req["id"].(string), "allow"); status != http.StatusNoContent {
		t.Fatalf("answer: status %d (%v)", status, body)
	}
	if running := waitStatus(t, tab, "login", "running"); running["reason"] != nil || running["request"] != nil {
		t.Errorf("status after Allow %v, want running with no Stop point", running)
	}
	openGate()
	// notes' Session still asks, unanswered, so the third is shop's.
	f.waitAutopilotSessions(c, 3)
	if got := f.autopilotSessionsOf(c, shop); len(got) != 2 {
		t.Errorf("shop has %d Autopilot Sessions after its turn ended done, want 2: %v", len(got), got)
	}
}
