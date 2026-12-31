package app_test

import (
	"reflect"
	"testing"
	"time"

	"github.com/coder/websocket"
)

// Autopilot status (ADR-0013): the snapshot carries every Feature's
// Autopilot status, and an "autopilot" event brings the change the moment
// one changes.

// statusIn returns Feature id's Autopilot status from an "autopilot" event
// or a snapshot, or nil.
func statusIn(t *testing.T, ev map[string]any, key, id string) map[string]any {
	t.Helper()
	list, _ := ev[key].([]any)
	for _, raw := range list {
		if s, _ := raw.(map[string]any); s["feature"] == id {
			return s
		}
	}
	return nil
}

// waitStatus reads events from tab until an "autopilot" event gives
// Feature id the Autopilot status kind, and returns that status.
func waitStatus(t *testing.T, tab *websocket.Conn, id, kind string) map[string]any {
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
		if s := statusIn(t, ev, "statuses", id); s != nil && s["kind"] == kind {
			return s
		}
	}
	t.Fatalf("Feature %s never became %s", id, kind)
	return nil
}

// The normal path through Approve spec: a Spec in Now waits for approval;
// once approved, Autopilot runs to-tickets (tracker.FeatureStep at
// StageSpec); that turn ends asking, a Stop point of its own.
func TestAutopilotStatusFollowsTheFeatureThroughApproveSpec(t *testing.T) {
	// The to-tickets turn holds until the test has seen it running, so a
	// slow machine can't end it first (#220).
	gate, openGate := turnGate(t)
	f := startAutopilotFh(t, script{"default": []any{map[string]any{"waitFile": gate}, map[string]any{"say": "Which labels?"}}}, "asking")
	c := f.authorisedClient()
	repo := realPath(t, newRepo(t, t.TempDir(), "shop"))
	scratch(t, repo, "search/spec.md", "# Search\n\n**Roadmap:** now\n\n**Status:** needs-triage\n")
	f.addProject(c, repo)
	tab, _, err := f.dialWS(c, f.origin())
	if err != nil {
		t.Fatal(err)
	}
	readEvent(t, tab) // the snapshot

	f.setAutopilot(c, repo, true)
	approve := waitStatus(t, tab, "search", "waiting")
	if approve["reason"] != "spec-approval" || approve["skill"] != "to-tickets" || approve["since"] == nil {
		t.Errorf("waiting status %v, want Approve spec before to-tickets, with the time it began", approve)
	}

	scratch(t, repo, "search/spec.md", "# Search\n\n**Roadmap:** now\n\n**Status:** ready-for-agent\n")
	running := waitStatus(t, tab, "search", "running")
	if running["skill"] != "to-tickets" || running["session"] == "" || running["project"] != repo {
		t.Errorf("running status %v, want to-tickets in a Session of %s", running, repo)
	}
	openGate()

	asking := waitStatus(t, tab, "search", "waiting")
	if asking["reason"] != "asking" {
		t.Errorf("waiting status %v, want reason asking", asking)
	}

	// A new tab gets the Autopilot status from its snapshot alone.
	fresh, _, err := f.dialWS(c, f.origin())
	if err != nil {
		t.Fatal(err)
	}
	if s := statusIn(t, readEvent(t, fresh), "autopilot", "search"); s == nil || s["reason"] != "asking" {
		t.Errorf("snapshot Autopilot status %v, want waiting, asking", s)
	}
}

// waitTool reads events from tab until an "autopilot" event gives Feature
// id a running Autopilot status on tool call tool.
func waitTool(t *testing.T, tab *websocket.Conn, id, tool string) {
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
		if s := statusIn(t, ev, "statuses", id); s != nil && s["kind"] == "running" && s["tool"] == tool {
			return
		}
	}
	t.Fatalf("Feature %s never showed tool call %q", id, tool)
}

// The live pulse (#205): a running Autopilot status carries the tool call
// its Session is on, the next tool call replaces it, and it is gone once
// the turn ends. After each tool call the Agent holds on a gate file, so
// the test, not a sleep, says when the turn moves on: fh may merge status
// updates that come close together (#153). Not a permission request: that
// makes the Autopilot status waiting (#561).
func TestARunningAutopilotStatusFollowsTheToolCalls(t *testing.T) {
	t.Parallel()
	gate1, open1 := turnGate(t)
	gate2, open2 := turnGate(t)
	f := startAutopilotFh(t, script{"default": []any{
		map[string]any{"tool": map[string]any{"id": "t1", "title": "Read internal/acp/client.go", "kind": "read", "status": "in_progress"}},
		map[string]any{"waitFile": gate1},
		map[string]any{"tool": map[string]any{"id": "t2", "title": "Edit web/src/Board.tsx", "kind": "edit", "status": "in_progress"}},
		map[string]any{"waitFile": gate2},
		map[string]any{"say": "Which labels?"},
	}}, "asking")
	c := f.authorisedClient()
	repo := realPath(t, newRepo(t, t.TempDir(), "shop"))
	scratch(t, repo, "search/spec.md", "# Search\n\n**Roadmap:** now\n\n**Status:** ready-for-agent\n")
	f.addProject(c, repo)
	tab := f.connectTab(c) // follows the Autopilot status

	f.setAutopilot(c, repo, true)
	waitTool(t, tab, "search", "Read internal/acp/client.go")
	open1()
	waitTool(t, tab, "search", "Edit web/src/Board.tsx")
	open2()

	if after := waitStatus(t, tab, "search", "waiting"); after["tool"] != nil {
		t.Errorf("status after the turn %v, want no tool call", after)
	}
}

// The status refresh runs the Autopilot decision on a fresh snapshot, so a
// Session that exits between two of the runner's looks shows on the next
// refresh, which the exit itself kicks (#681, ADR 0030). The runner looks
// once, when the switch goes on, and not again for an hour: the exited
// Stop point it records on its next look is not there yet, so the badge
// can't have come from it. Search, Startable too, is no longer busy with
// login, whose exited turn takes no turn slot (#351).
func TestASessionThatExitsBetweenLooksShowsOnTheNextStatusRefresh(t *testing.T) {
	t.Parallel()
	gate, openGate := turnGate(t)
	opts := autopilotOptions(t, t.TempDir(), script{"default": []any{map[string]any{"waitFile": gate}, map[string]any{"exit": 3}}}, verdicts(t, "done"))
	opts.AutopilotInterval = time.Hour
	f := startFhWith(t, opts)
	c := f.authorisedClient()
	repo := realPath(t, newRepo(t, t.TempDir(), "shop"))
	scratch(t, repo, "login/spec.md", nowSpec("Login"))
	scratch(t, repo, "login/issues/01-form.md", ticket("01", "Login form", "ready-for-agent", "None"))
	scratch(t, repo, "search/spec.md", nowSpec("Search"))
	scratch(t, repo, "search/issues/01-box.md", ticket("01", "Search box", "ready-for-agent", "None"))
	f.addProject(c, repo)
	tab := f.connectTab(c)
	f.setAutopilotTurns(c, repo, 1)

	id := f.waitAutopilotSessions(c, 1)[0]["id"].(string)
	waitStatus(t, tab, "login", "running")
	openGate()

	st := waitStatus(t, tab, "login", "waiting")
	if st["reason"] != "exited" || st["session"] != id || st["ticket"] != "01" {
		t.Errorf("login %v, want waiting, exited, in Session %s on Ticket 01", st, id)
	}
	if st := snapshotStatus(t, f, c, "search"); st["kind"] != "idle" || busyWith(st) != nil {
		t.Errorf("search %v, want idle, not busy with login", st)
	}
	keys := []string{"kind", "ticket", "session", "reason"}
	want := []map[string]any{{"kind": "skill", "ticket": "01", "session": id}}
	if got := eventsOf(t, f.autopilotFeatures(c, repo), "login", keys...); !reflect.DeepEqual(got, want) {
		t.Errorf("login's history %v, want only the skill: no look since the exit", got)
	}
}

// fh works the off status out too, so the UI never makes one up: a Feature
// in Now with Autopilot off for its Project says so, one outside Now says
// that instead.
func TestAProjectWithAutopilotOffGetsOffStatusesWithTheirReason(t *testing.T) {
	f := startAutopilotFh(t, script{"default": []any{map[string]any{"say": "ok"}}}, "done")
	c := f.authorisedClient()
	repo := realPath(t, newRepo(t, t.TempDir(), "shop"))
	scratch(t, repo, "search/spec.md", "# Search\n\n**Roadmap:** now\n\n**Status:** ready-for-agent\n")
	scratch(t, repo, "billing/spec.md", "# Billing\n\n**Roadmap:** next\n")
	tab, _, err := f.dialWS(c, f.origin())
	if err != nil {
		t.Fatal(err)
	}
	readEvent(t, tab) // the snapshot, from before the Project

	f.addProject(c, repo)
	off := waitStatus(t, tab, "search", "off")
	if off["reason"] != "autopilot-off" {
		t.Errorf("search %v, want off because the Project has Autopilot off", off)
	}

	fresh, _, err := f.dialWS(c, f.origin())
	if err != nil {
		t.Fatal(err)
	}
	if s := statusIn(t, readEvent(t, fresh), "autopilot", "billing"); s == nil || s["kind"] != "off" || s["reason"] != "not-in-now" {
		t.Errorf("billing %v, want off, not in Now", s)
	}
}
