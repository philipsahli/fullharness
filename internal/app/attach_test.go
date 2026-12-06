package app_test

import (
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/coder/websocket"
)

// attachRepo is a Project with one Feature, login, and its Ticket 01, which
// nobody has started.
func attachRepo(t *testing.T, name string) string {
	t.Helper()
	repo := realPath(t, newRepo(t, t.TempDir(), name))
	scratch(t, repo, "login/spec.md", "# Login\n")
	scratch(t, repo, "login/issues/01-form.md", ticket("01", "Login form", "ready-for-agent", "None"))
	return repo
}

// noLink: a Session summary without a Feature, which the rail lists as Loose.
func noLink(s map[string]any) bool { return s["link"] == nil }

func TestAttachMovesALooseSessionIntoAFeatureAndDetachMakesItLooseAgain(t *testing.T) {
	t.Parallel()
	repo := attachRepo(t, "shop")
	f := startFhWithAgent(t, script{})
	c := f.authorisedClient()
	f.addProject(c, repo)
	tab, other := f.connectTab(c), f.connectTab(c)

	id := f.startSession(c, map[string]any{"project": repo, "branch": "tidy", "agent": "claude"})
	loose := waitState(t, tab, id, "idle")
	if !noLink(loose) {
		t.Fatalf("a Session started without a Ticket has link %v, want none", loose["link"])
	}
	wt, _ := loose["worktree"].(string)
	branch := git(t, wt, "branch", "--show-current")

	if status, body := f.post(c, "/api/sessions/"+id+"/attach", map[string]any{"feature": "login"}); status != http.StatusNoContent {
		t.Fatalf("attach: status %d (%v)", status, body)
	}
	// Every open tab gets the Session with its Feature.
	for name, conn := range map[string]*websocket.Conn{"the tab that attached": tab, "another tab": other} {
		sum := waitFor(t, conn, id, "attached", func(s map[string]any) bool { return s["link"] != nil })
		if got := asJSON(sum["link"]); got != `{"attached":true,"feature":"login"}` {
			t.Errorf("%s: link = %s, want the Feature login, marked as attached by the user", name, got)
		}
		if sum["worktree"] != wt {
			t.Errorf("%s: Worktree = %v after attach, want %s as before", name, sum["worktree"], wt)
		}
	}
	if got := git(t, wt, "branch", "--show-current"); got != branch {
		t.Errorf("branch = %s after attach, want %s as before", got, branch)
	}
	// An attached Session works on no Ticket in particular: 01 stays Startable.
	if tk := ticketByNumber(t, featureByID(t, f.board(c, repo), "login"), "01"); tk["stage"] != "tickets" || tk["startable"] != true {
		t.Errorf("Ticket 01 = %v, want still at Tickets and Startable", tk)
	}

	f.stop()
	restarted := startFhWith(t, f.opts)
	rc := restarted.authorisedClient()
	sessions := objects(t, restarted.state(rc), "sessions")
	if len(sessions) != 1 || asJSON(sessions[0]["link"]) != `{"attached":true,"feature":"login"}` {
		t.Fatalf("sessions after restart = %v, want the Session still attached to login (state.json)", sessions)
	}

	rtab := restarted.connectTab(rc)
	if status, body := restarted.post(rc, "/api/sessions/"+id+"/detach", nil); status != http.StatusNoContent {
		t.Fatalf("detach: status %d (%v)", status, body)
	}
	sum := waitFor(t, rtab, id, "detached", noLink)
	if sum["worktree"] != wt {
		t.Errorf("Worktree = %v after detach, want %s as before", sum["worktree"], wt)
	}
	if got := git(t, wt, "branch", "--show-current"); got != branch {
		t.Errorf("branch = %s after detach, want %s as before", got, branch)
	}
	if sessions := objects(t, restarted.state(rc), "sessions"); len(sessions) != 1 || !noLink(sessions[0]) {
		t.Errorf("sessions after detach = %v, want the Session without a Feature", sessions)
	}
}

// Spec #510: a Session with a Feature has the Feature's title as its
// Purpose. Detach takes that back, so the Loose row is not named after a
// Feature the Session left; a Purpose the user typed stays through both.
func TestAttachGivesTheFeaturesTitleAsPurposeAndDetachTakesItBack(t *testing.T) {
	t.Parallel()
	repo := attachRepo(t, "shop")
	f := startFhWithAgent(t, script{})
	c := f.authorisedClient()
	f.addProject(c, repo)
	tab := f.connectTab(c)

	plain := f.startSession(c, map[string]any{"project": repo, "branch": "tidy", "agent": "claude"})
	waitState(t, tab, plain, "idle")
	typed := f.startSession(c, map[string]any{"project": repo, "branch": "notes", "agent": "claude"})
	waitState(t, tab, typed, "idle")
	setPurpose(t, f, c, typed, "Tidy the notes")

	for _, id := range []string{plain, typed} {
		if status, body := f.post(c, "/api/sessions/"+id+"/attach", map[string]any{"feature": "login"}); status != http.StatusNoContent {
			t.Fatalf("attach %s: status %d (%v)", id, status, body)
		}
	}
	if text, source := purposeOf(t, f, c, plain); text != "Login" || source != "feature" {
		t.Errorf("Purpose after attach = %v (%v), want the Feature's title Login", text, source)
	}
	if text, _ := purposeOf(t, f, c, typed); text != "Tidy the notes" {
		t.Errorf("typed Purpose after attach = %v, want the user's Tidy the notes", text)
	}

	for _, id := range []string{plain, typed} {
		if status, body := f.post(c, "/api/sessions/"+id+"/detach", nil); status != http.StatusNoContent {
			t.Fatalf("detach %s: status %d (%v)", id, status, body)
		}
	}
	if text, source := purposeOf(t, f, c, plain); text != nil || source != nil {
		t.Errorf("Purpose after detach = %v (%v), want none: the Session left the Feature", text, source)
	}
	if text, _ := purposeOf(t, f, c, typed); text != "Tidy the notes" {
		t.Errorf("typed Purpose after detach = %v, want the user's Tidy the notes", text)
	}
}

func TestOnlyASessionTheUserAttachedCanBeDetached(t *testing.T) {
	t.Parallel()
	repo := attachRepo(t, "shop")
	f := startFhWithAgent(t, script{})
	c := f.authorisedClient()
	f.addProject(c, repo)
	tab := f.connectTab(c)

	fromTicket := f.startSession(c, map[string]any{"project": repo, "branch": "1-form", "agent": "claude",
		"link": map[string]any{"feature": "login", "ticket": "01"}})
	waitState(t, tab, fromTicket, "idle")
	fromSpec := f.startSession(c, map[string]any{"project": repo, "branch": "tickets", "agent": "claude",
		"link": map[string]any{"feature": "login"}})
	waitState(t, tab, fromSpec, "idle")
	loose := f.startSession(c, map[string]any{"project": repo, "branch": "tidy", "agent": "claude"})
	waitState(t, tab, loose, "idle")

	for name, id := range map[string]string{"a Ticket": fromTicket, "a Spec": fromSpec} {
		status, body := f.post(c, "/api/sessions/"+id+"/detach", nil)
		if status != http.StatusConflict || !strings.Contains(fmt.Sprint(body["error"]), "started from") {
			t.Errorf("detach a Session started from %s: status %d (%v), want 409 saying it was started from its Feature", name, status, body)
		}
	}
	if status, body := f.post(c, "/api/sessions/"+loose+"/detach", nil); status != http.StatusConflict {
		t.Errorf("detach a Loose Session: status %d (%v), want 409", status, body)
	}
	for _, s := range objects(t, f.state(c), "sessions") {
		if s["id"] != loose && noLink(s) {
			t.Errorf("Session %v lost its link, want it kept: it was started from the Feature", s["id"])
		}
	}
}

// A Shipped Feature takes no more work: Attach refuses it, as the picker
// leaves it out.
func TestAttachRefusesAClosedFeature(t *testing.T) {
	t.Parallel()
	repo := attachRepo(t, "shop")
	scratch(t, repo, "search/spec.md", "# Search\n\n**Status:** done\n")
	f := startFhWithAgent(t, script{})
	c := f.authorisedClient()
	f.addProject(c, repo)
	tab := f.connectTab(c)
	loose := f.startSession(c, map[string]any{"project": repo, "branch": "tidy", "agent": "claude"})
	waitState(t, tab, loose, "idle")
	if closed := featureByID(t, f.board(c, repo), "search"); closed["closed"] != true {
		t.Fatalf("Feature search = %v, want it closed", closed)
	}

	status, body := f.post(c, "/api/sessions/"+loose+"/attach", map[string]any{"feature": "search"})
	if msg := fmt.Sprint(body["error"]); status != http.StatusConflict || !strings.Contains(msg, "Search is closed") {
		t.Errorf("attach to a closed Feature: status %d (%v), want 409 saying Search is closed", status, body)
	}
	if s := objects(t, f.state(c), "sessions"); len(s) != 1 || !noLink(s[0]) {
		t.Errorf("sessions = %v, want the Session still Loose", s)
	}
}

func TestAttachRefusesWhatIsNoFeatureOfTheSessionsProject(t *testing.T) {
	t.Parallel()
	shop := attachRepo(t, "shop")
	notes := realPath(t, newRepo(t, t.TempDir(), "notes"))
	scratch(t, notes, "search/spec.md", "# Search\n")
	f := startFhWithAgent(t, script{})
	c := f.authorisedClient()
	f.addProject(c, shop)
	f.addProject(c, notes)
	tab := f.connectTab(c)

	loose := f.startSession(c, map[string]any{"project": shop, "branch": "tidy", "agent": "claude"})
	waitState(t, tab, loose, "idle")
	for what, feature := range map[string]string{
		"a Feature of another Project": "search",
		"a number that is no Feature":  "99",
		"a Ticket":                     "01",
	} {
		status, body := f.post(c, "/api/sessions/"+loose+"/attach", map[string]any{"feature": feature})
		if msg := fmt.Sprint(body["error"]); status != http.StatusBadRequest || !strings.Contains(msg, feature+" is not a Feature of shop") {
			t.Errorf("attach to %s: status %d (%v), want 400 saying %s is not a Feature of shop", what, status, body, feature)
		}
	}
	if status, body := f.post(c, "/api/sessions/"+loose+"/attach", map[string]any{}); status != http.StatusBadRequest {
		t.Errorf("attach without a Feature: status %d (%v), want 400", status, body)
	}
	if status, body := f.post(c, "/api/sessions/nope/attach", map[string]any{"feature": "login"}); status != http.StatusNotFound {
		t.Errorf("attach an unknown Session: status %d (%v), want 404", status, body)
	}
	if s := objects(t, f.state(c), "sessions"); len(s) != 1 || !noLink(s[0]) {
		t.Errorf("sessions = %v, want the Session still Loose after the refusals", s)
	}

	// A Session that has a Feature, and an Idea's Session, are not Loose.
	fromTicket := f.startSession(c, map[string]any{"project": shop, "branch": "1-form", "agent": "claude",
		"link": map[string]any{"feature": "login", "ticket": "01"}})
	waitState(t, tab, fromTicket, "idle")
	idea := f.startSession(c, map[string]any{"project": shop, "agent": "claude", "idea": "Dark mode"})
	waitEnded(t, tab, idea)
	for what, id := range map[string]string{"a Ticket's Session": fromTicket, "an Idea's Session": idea} {
		if status, body := f.post(c, "/api/sessions/"+id+"/attach", map[string]any{"feature": "login"}); status != http.StatusConflict {
			t.Errorf("attach %s: status %d (%v), want 409", what, status, body)
		}
	}
	for _, s := range objects(t, f.state(c), "sessions") {
		if s["id"] == fromTicket && asJSON(s["link"]) != `{"feature":"login","ticket":"01"}` {
			t.Errorf("the Ticket's Session has link %s, want its own kept", asJSON(s["link"]))
		}
	}
}
