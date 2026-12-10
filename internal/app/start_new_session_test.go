package app_test

import (
	"net/http"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// Start as new Session on a refused message (#576): one click starts a
// Loose Session in the old Session's Project with its Agent, in a new
// Worktree, with the refused message as its first prompt.

// startAsNew clicks Start as new Session on Session id's refused message
// and returns the new Session's summary.
func (f *fh) startAsNew(c *http.Client, id, refused string) map[string]any {
	f.t.Helper()
	status, body := f.refusedAction(c, id, refused, "start-new-session")
	if status != http.StatusCreated || body["id"] == nil {
		f.t.Fatalf("start as new Session: status %d (%v), want 201 with the new Session", status, body)
	}
	return body
}

func TestStartAsNewSessionStartsALooseSessionWithTheRefusedMessage(t *testing.T) {
	t.Parallel()
	f, _ := startFhChecking(t, script{"default": []any{map[string]any{"say": "ok"}}}, "scope_check = true")
	c := f.authorisedClient()
	repo := realPath(t, newRepo(t, t.TempDir(), "shop"))
	f.addProject(c, repo)
	tab := f.connectTab(c)
	// The old Session runs with auto-approve, which the new one must not copy.
	id := f.startSession(c, map[string]any{"project": repo, "worktree": repo, "agent": "claude", "autoApprove": true})
	waitState(t, tab, id, "idle")
	setPurpose(t, f, c, id, "Tidy the README")
	waitPurpose(t, tab, id, "Tidy the README")
	text := "[out] fix the billing page\n\n  and its footer "
	refused := f.refuse(c, id, text)

	s := f.startAsNew(c, id, refused)
	newID := s["id"].(string)
	if newID == id || s["project"] != repo || s["agent"] != "claude" || s["worktree"] == repo || s["worktree"] == "" {
		t.Errorf("new Session = %v, want another Session in %s with claude, in a new Worktree", s, repo)
	}
	if s["link"] != nil || s["idea"] != nil || s["autoApprove"] != false || s["autopilot"] != nil {
		t.Errorf("new Session = %v, want it Loose, with a new Session's defaults", s)
	}
	waitTurn(t, tab, newID)
	if got := userTexts(f.transcript(c, newID)); !slices.Equal(got, []string{text}) {
		t.Errorf("new Session's user turns %q, want the refused message exactly as typed", got)
	}
	if got := userTexts(f.transcript(c, id)); len(got) != 0 {
		t.Errorf("old Session's user turns %q, want none: its Agent never gets the message", got)
	}
	if r := refusedOf(t, f, c, id); r != nil {
		t.Errorf("old Session's refused = %v, want none", r)
	}
	if recs := scopeRecords(t, f.opts.Dir); len(recs) != 1 || recs[0]["button"] != "start-new-session" {
		t.Errorf("records %v, want the check with button start-new-session", recs)
	}
	// A second click, from another tab, finds nothing to act on.
	if status, _ := f.refusedAction(c, id, refused, "start-new-session"); status != http.StatusConflict {
		t.Errorf("a second click: status %d, want 409", status)
	}
}

func TestStartAsNewSessionPicksABranchThatIsFree(t *testing.T) {
	t.Parallel()
	f, _ := startFhChecking(t, script{"default": []any{map[string]any{"say": "ok"}}}, "scope_check = true")
	c, _, id := idleWithPurpose(t, f)

	// The same text twice: the second Session's branch would be the first's.
	first := f.startAsNew(c, id, f.refuse(c, id, "[out] fix the billing page"))
	second := f.startAsNew(c, id, f.refuse(c, id, "[out] fix the billing page"))
	if first["worktree"] == second["worktree"] || first["title"] == second["title"] {
		t.Errorf("Worktrees %v and %v on %v and %v, want two", first["worktree"], second["worktree"], first["title"], second["title"])
	}
}

func TestAFailedStartKeepsTheRefusedMessage(t *testing.T) {
	t.Parallel()
	f, _ := startFhChecking(t, script{"default": []any{map[string]any{"say": "ok"}}}, "scope_check = true")
	c, _, id, repo := newSessionIn(t, f, "")
	setPurpose(t, f, c, id, "Tidy the README")
	// A file where the Project's Worktrees go: git can't create one.
	writeFile(t, filepath.Join(filepath.Dir(repo), filepath.Base(repo)+".worktrees"), "in the way")
	refused := f.refuse(c, id, "[out] fix the billing page")

	status, body := f.refusedAction(c, id, refused, "start-new-session")
	if msg, _ := body["error"].(string); status != http.StatusInternalServerError || !strings.Contains(msg, "shop.worktrees") {
		t.Fatalf("start as new Session: status %d (%v), want 500 with git's reason", status, body)
	}
	if r := refusedOf(t, f, c, id); r == nil || r["id"] != refused || r["text"] != "[out] fix the billing page" {
		t.Errorf("refused = %v, want the message kept", r)
	}
	if n := len(objects(t, f.state(c), "sessions")); n != 1 {
		t.Errorf("%d Sessions, want only the old one", n)
	}
	if recs := scopeRecords(t, f.opts.Dir); len(recs) != 1 || recs[0]["button"] != nil {
		t.Errorf("records %v, want no button recorded", recs)
	}
}
