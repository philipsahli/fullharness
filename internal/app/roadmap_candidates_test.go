package app_test

import (
	"bytes"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/philipsahli/fullharness/internal/app"
	"github.com/philipsahli/fullharness/internal/autopilot"
)

// Roadmap candidates (#702): when no Feature in Now has a Startable
// Ticket, Autopilot proposes up to 3 Features to move to Now, as a Stop
// point of the Project in the Inbox. Accept moves one to Now through the
// Roadmap write and steps the Project; Dismiss keeps that list away until
// the board changes it. Neither takes the Project's turn slot.

// candidatesRepo is a Project with nothing in Now: search in Next with a
// ready Ticket, and billing, an approved Spec in Later with a ready one.
func candidatesRepo(t *testing.T) string {
	t.Helper()
	repo := realPath(t, newRepo(t, t.TempDir(), "shop"))
	scratch(t, repo, "search/spec.md", "# Search\n\n**Roadmap:** next\n")
	scratch(t, repo, "search/issues/01-box.md", ticket("01", "Search box", "ready-for-agent", "None"))
	scratch(t, repo, "billing/spec.md", "# Billing\n\n**Roadmap:** later\n\n**Status:** ready-for-agent\n")
	scratch(t, repo, "billing/issues/01-invoice.md", ticket("01", "Invoice", "ready-for-agent", "None"))
	return repo
}

var candidatesWant = []autopilot.Candidate{
	{Feature: "search", Ref: ".scratch/search/spec.md", Title: "Search", Why: "in Next, 1 ready Ticket"},
	{Feature: "billing", Ref: ".scratch/billing/spec.md", Title: "Billing", Why: "approved Spec with 1 ready Ticket"},
}

// candidatesOf is the Roadmap candidates Stop point in l's decision: the
// status with no Feature. ok is false when the Project waits at none.
func candidatesOf(l autopilot.Look) (st autopilot.Status, ok bool) {
	for _, s := range l.Statuses {
		if s.OfProject() && s.Reason == autopilot.ReasonRoadmapCandidates {
			return s, true
		}
	}
	return autopilot.Status{}, false
}

// waitsAtCandidates settles project and checks that it waits at Roadmap
// candidates with want, taking no turn slot.
func (f *fh) waitsAtCandidates(project string, want []autopilot.Candidate) {
	f.t.Helper()
	l := f.settle(project)
	st, ok := candidatesOf(l)
	if !ok || st.Kind != autopilot.StatusWaiting || !reflect.DeepEqual(st.Candidates, want) {
		f.t.Fatalf("Roadmap candidates %+v (found %v), want waiting with %+v; statuses %+v", st, ok, want, l.Statuses)
	}
	if len(l.Turns) > 0 {
		f.t.Fatalf("turns %+v, want none: Roadmap candidates take no turn slot", l.Turns)
	}
}

func (f *fh) acceptCandidate(c *http.Client, project, feature string) (int, map[string]any) {
	f.t.Helper()
	return f.post(c, "/api/autopilot/accept-candidate", map[string]any{"project": project, "feature": feature})
}

func (f *fh) dismissCandidates(c *http.Client, project string, features ...string) (int, map[string]any) {
	f.t.Helper()
	return f.post(c, "/api/autopilot/dismiss-candidates", map[string]any{"project": project, "candidates": features})
}

func TestAcceptARoadmapCandidateMovesItToNowAndStartsItsTicket(t *testing.T) {
	t.Parallel()
	f := startSlowAutopilotFh(t, script{"default": []any{map[string]any{"say": "Opened a PR."}}}, "asking")
	c := f.authorisedClient()
	repo := candidatesRepo(t)
	f.addProject(c, repo)
	f.setAutopilot(c, repo, true)
	f.waitsAtCandidates(repo, candidatesWant)
	// The list was recorded once: further looks record nothing.
	f.idleLooks(repo, 2)

	status, body := f.acceptCandidate(c, repo, "search")

	if status != http.StatusNoContent {
		t.Fatalf("accept: status %d, body %v", status, body)
	}
	if b, _ := os.ReadFile(filepath.Join(repo, ".scratch/search/spec.md")); !strings.Contains(string(b), "**Roadmap:** now") {
		t.Errorf("spec.md after Accept:\n%s\nwant it in Now", b)
	}
	// Autopilot looks only once an hour here: a Session now is Accept's step.
	s := f.waitAutopilotSessions(c, 1)[0]
	if link, _ := s["link"].(map[string]any); link["feature"] != "search" {
		t.Errorf("Autopilot started %v, want search's Ticket", link)
	}
	if st, ok := candidatesOf(f.look(repo)); ok {
		t.Errorf("Roadmap candidates %+v while search's turn takes the turn slot, want none", st)
	}
}

func TestDismissedRoadmapCandidatesComeBackOnlyWhenTheBoardChangesThem(t *testing.T) {
	t.Parallel()
	f := startSlowAutopilotFh(t, script{"default": []any{map[string]any{"say": "ok"}}}, "asking")
	c := f.authorisedClient()
	repo := candidatesRepo(t)
	f.addProject(c, repo)
	f.setAutopilot(c, repo, true)
	f.waitsAtCandidates(repo, candidatesWant)

	if status, body := f.dismissCandidates(c, repo, "search", "billing"); status != http.StatusNoContent {
		t.Fatalf("dismiss: status %d, body %v", status, body)
	}

	if st, ok := candidatesOf(f.settle(repo)); ok {
		t.Fatalf("Roadmap candidates %+v after Dismiss, want none until the board changes", st)
	}
	f.idleLooks(repo, 2)

	// Another Feature comes into Next: a new list, recorded at the next
	// look. The local board lists its Features by folder name.
	scratch(t, repo, "export/spec.md", "# Export\n\n**Roadmap:** next\n")
	l := f.look(repo)
	if len(l.Did) != 1 || l.Did[0].Kind != autopilot.KindStop || l.Did[0].Reason != autopilot.ReasonRoadmapCandidates ||
		!reflect.DeepEqual(l.Did[0].Candidates, []string{"export", "search", "billing"}) {
		t.Errorf("the look after the change did %+v, want the new list recorded", l.Did)
	}
	if len(f.autopilotSessions(c)) > 0 {
		t.Error("Autopilot started a Session; Roadmap candidates start nothing")
	}
}

func TestDismissNeedsTheList(t *testing.T) {
	t.Parallel()
	f := startSlowAutopilotFh(t, script{"default": []any{map[string]any{"say": "ok"}}}, "asking")
	c := f.authorisedClient()
	repo := candidatesRepo(t)
	f.addProject(c, repo)

	if status, _ := f.dismissCandidates(c, repo); status != http.StatusBadRequest {
		t.Errorf("dismiss with no list: status %d, want 400", status)
	}
}

// Accept takes only a Feature of the list the Project waits at now: one
// not on the board is 404, one on it but not proposed is 409, and neither
// moves anything.
func TestAcceptNeedsAFeatureOfTheCurrentList(t *testing.T) {
	t.Parallel()
	f := startSlowAutopilotFh(t, script{"default": []any{map[string]any{"say": "ok"}}}, "asking")
	c := f.authorisedClient()
	repo := candidatesRepo(t)
	// Not approved, no ready Ticket: on the board, never a candidate.
	scratch(t, repo, "archive/spec.md", "# Archive\n\n**Roadmap:** later\n")
	f.addProject(c, repo)
	f.setAutopilot(c, repo, true)
	f.waitsAtCandidates(repo, candidatesWant)

	if status, _ := f.acceptCandidate(c, repo, "nope"); status != http.StatusNotFound {
		t.Errorf("accept of a Feature not on the board: status %d, want 404", status)
	}
	if status, _ := f.acceptCandidate(c, repo, "archive"); status != http.StatusConflict {
		t.Errorf("accept of a Feature that is no candidate: status %d, want 409", status)
	}
	if b, _ := os.ReadFile(filepath.Join(repo, ".scratch/archive/spec.md")); !strings.Contains(string(b), "**Roadmap:** later") {
		t.Errorf("archive's spec.md after a refused Accept:\n%s\nwant it still in Later", b)
	}

	// With Autopilot off the Project waits at no Stop point: nothing to
	// accept.
	f.setAutopilot(c, repo, false)
	if status, _ := f.acceptCandidate(c, repo, "search"); status != http.StatusConflict {
		t.Errorf("accept with Autopilot off: status %d, want 409", status)
	}
	if b, _ := os.ReadFile(filepath.Join(repo, ".scratch/search/spec.md")); !strings.Contains(string(b), "**Roadmap:** next") {
		t.Errorf("search's spec.md after Accept with Autopilot off:\n%s\nwant it still in Next", b)
	}
}

// A Project with no tracker has no Roadmap to write: 400, as the Roadmap
// move answers, not gh's 502.
func TestAcceptInAProjectWithNoTracker(t *testing.T) {
	t.Parallel()
	f := startSlowAutopilotFh(t, script{"default": []any{map[string]any{"say": "ok"}}}, "asking")
	c := f.authorisedClient()
	repo := realPath(t, newRepo(t, t.TempDir(), "plain"))
	f.addProject(c, repo)

	if status, body := f.acceptCandidate(c, repo, "search"); status != http.StatusBadRequest {
		t.Errorf("accept in a Project with no tracker: status %d (%v), want 400", status, body)
	}
}

// A Feature the user moves out of Now with fh is no Roadmap candidate for
// 7 days (autopilot.LeftNowWait): proposing it back at once would undo the
// move.
func TestAFeatureMovedOutOfNowIsNoCandidateForAWhile(t *testing.T) {
	t.Parallel()
	f := startSlowAutopilotFh(t, script{"default": []any{map[string]any{"say": "ok"}}}, "asking")
	c := f.authorisedClient()
	repo := candidatesRepo(t)
	scratch(t, repo, "export/spec.md", "# Export\n\n**Roadmap:** now\n")
	f.addProject(c, repo)
	f.setAutopilot(c, repo, true)
	f.waitsAtCandidates(repo, candidatesWant)

	if status, body := f.post(c, "/api/tracker/roadmap", map[string]any{"project": repo, "ref": ".scratch/export/spec.md", "group": "next"}); status != http.StatusNoContent {
		t.Fatalf("move export to Next: status %d, body %v", status, body)
	}

	// export is in Next now, first in board order, yet not proposed.
	f.waitsAtCandidates(repo, candidatesWant)
}

// fh status prints the Project's Stop point on a line of its own, and
// still says no Feature is in Now. It reads the status goroutine's last
// round, so the test polls it until that round has the Stop point.
func TestStatusPrintsRoadmapCandidates(t *testing.T) {
	t.Parallel()
	f := startSlowAutopilotFh(t, script{"default": []any{map[string]any{"say": "ok"}}}, "asking")
	c := f.authorisedClient()
	repo := candidatesRepo(t)
	f.addProject(c, repo)
	f.setAutopilot(c, repo, true)
	f.waitsAtCandidates(repo, candidatesWant)

	const want = "  Waiting · Roadmap candidates · #search, #billing\n"
	var text string
	for deadline := time.Now().Add(waitBudget); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) { //nolint:forbidigo // polls inside a deadline loop
		var out bytes.Buffer
		if err := app.PrintStatus(f.opts.Dir, &out, false); err != nil {
			t.Fatal(err)
		}
		if text = out.String(); strings.Contains(text, want) {
			break
		}
	}
	for _, line := range []string{want, "  No Feature in Now\n"} {
		if !strings.Contains(text, line) {
			t.Errorf("fh status printed\n%s\nwant a line %q", text, line)
		}
	}
}

// fh.log names the Stop point (#661): one "autopilot status" line of the
// Project, with no Feature, naming the reason and the list, and no second
// line while the list stays the same.
func TestRoadmapCandidatesLogOneStatusLinePerList(t *testing.T) {
	t.Parallel()
	logs := newLogSink()
	opts := autopilotOptions(t, t.TempDir(), script{"default": []any{map[string]any{"say": "ok"}}}, verdicts(t, "asking"))
	opts.AutopilotInterval = time.Hour
	opts.Stderr = logs
	f := startFhWith(t, opts)
	c := f.authorisedClient()
	repo := candidatesRepo(t)
	f.addProject(c, repo)
	f.setAutopilot(c, repo, true)

	line := nextStatus(t, logs, "", "waiting")
	wantIn(t, line, "project="+repo, "reason=roadmap-candidates", "candidates=search,billing")

	// A Feature waiting for its Spec's approval comes into Now: the list stays the
	// same. Its own line marks a later status round, after which the
	// Project still has its one line.
	scratch(t, repo, "notes/spec.md", "# Notes\n\n**Roadmap:** later\n")
	// The move kicks a status round.
	if status, body := f.post(c, "/api/tracker/roadmap", map[string]any{"project": repo, "ref": ".scratch/notes/spec.md", "group": "now"}); status != http.StatusNoContent {
		t.Fatalf("move notes to Now: status %d, body %v", status, body)
	}
	nextStatus(t, logs, "notes", "")
	if lines := statusLines(logs, ""); len(lines) != 1 {
		t.Errorf("the Project's status lines:\n%s\nwant one", strings.Join(lines, "\n"))
	}
}
