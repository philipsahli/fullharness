package app_test

import (
	"net/http"
	"strings"
	"testing"

	"github.com/coder/websocket"
)

// purposeOf returns Session id's Purpose and its source from GET /api/state.
func purposeOf(t *testing.T, f *fh, c *http.Client, id string) (text, source any) {
	t.Helper()
	for _, s := range objects(t, f.state(c), "sessions") {
		if s["id"] == id {
			return s["purpose"], s["purposeSource"]
		}
	}
	t.Fatalf("no Session %s in the state", id)
	return nil, nil
}

// setPurpose edits Session id's Purpose the way the Session header does.
func setPurpose(t *testing.T, f *fh, c *http.Client, id, text string) {
	t.Helper()
	if status, body := f.post(c, "/api/sessions/"+id+"/purpose", map[string]any{"text": text}); status != http.StatusNoContent {
		t.Fatalf("set Purpose: status %d (%v)", status, body)
	}
}

// waitPurpose reads events from tab until Session id has Purpose want.
func waitPurpose(t *testing.T, tab *websocket.Conn, id, want string) map[string]any {
	t.Helper()
	return waitFor(t, tab, id, "Purpose "+want, func(s map[string]any) bool { return s["purpose"] == want })
}

func TestASessionStartedFromATicketHasTheTicketAsItsPurpose(t *testing.T) {
	t.Parallel()
	repo := loginSpecRepo(t)
	f := startFhWithAgent(t, script{})
	c := f.authorisedClient()
	f.addProject(c, repo)
	tab := f.connectTab(c)

	id := f.startSession(c, map[string]any{"project": repo, "branch": "2-login-form", "agent": "claude",
		"link": map[string]any{"feature": "1", "ticket": "2"}})
	sum := waitState(t, tab, id, "idle")

	if sum["purpose"] != "Ticket #2: Login form (with OAuth!)" || sum["purposeSource"] != "ticket" {
		t.Errorf("purpose, source = %v, %v; want the Ticket's number and title, from the Ticket", sum["purpose"], sum["purposeSource"])
	}
}

func TestASessionStartedFromASpecHasTheFeaturesTitleAsItsPurpose(t *testing.T) {
	t.Parallel()
	repo := loginSpecRepo(t)
	f := startFhWithAgent(t, script{})
	c := f.authorisedClient()
	f.addProject(c, repo)
	tab := f.connectTab(c)

	id := f.startSession(c, map[string]any{"project": repo, "branch": "1-spec-login", "agent": "claude",
		"link": map[string]any{"feature": "1"}})
	sum := waitState(t, tab, id, "idle")

	if sum["purpose"] != "Spec: Login" || sum["purposeSource"] != "feature" {
		t.Errorf("purpose, source = %v, %v; want the Feature's title, from the Feature", sum["purpose"], sum["purposeSource"])
	}
}

func TestAGrillNewIdeaSessionHasTheIdeasNameAsItsPurpose(t *testing.T) {
	t.Parallel()
	repo := realPath(t, newRepo(t, t.TempDir(), "notes"))
	f := startFhWithAgent(t, script{})
	c := f.authorisedClient()
	f.addProject(c, repo)
	tab := f.connectTab(c)

	id := f.startSession(c, map[string]any{"project": repo, "agent": "claude", "idea": "Dark mode", "prompt": "/grill-with-docs "})
	sum := waitEnded(t, tab, id)

	if sum["purpose"] != "Dark mode" || sum["purposeSource"] != "idea" {
		t.Errorf("purpose, source = %v, %v; want the Idea's name, from the Idea", sum["purpose"], sum["purposeSource"])
	}
}

func TestASessionStartedWithOnlyAPromptHasNoPurpose(t *testing.T) {
	t.Parallel()
	f := startFhWithAgent(t, script{})
	c, _, id, _ := newSessionIn(t, f, "tidy the README")

	if text, source := purposeOf(t, f, c, id); text != nil || source != nil {
		t.Errorf("purpose, source = %v, %v; want none: nothing derives it from the prompt yet (#573)", text, source)
	}
}

func TestAnEditedPurposeShowsInEveryTabAsOneLine(t *testing.T) {
	t.Parallel()
	f := startFhWithAgent(t, script{})
	c, tab, id, _ := newSessionIn(t, f, "tidy the README")
	waitEnded(t, tab, id)
	other := f.connectTab(c)

	setPurpose(t, f, c, id, "  Tidy the README\n and its   links ")

	for name, conn := range map[string]*websocket.Conn{"the first tab": tab, "the second tab": other} {
		if sum := waitPurpose(t, conn, id, "Tidy the README and its links"); sum["purposeSource"] != "user" {
			t.Errorf("%s: source = %v, want user", name, sum["purposeSource"])
		}
	}
}

func TestAPurposeIsRefusedWhenTooLongOrForNoSession(t *testing.T) {
	t.Parallel()
	f := startFhWithAgent(t, script{})
	c, tab, id, _ := newSessionIn(t, f, "tidy the README")
	waitEnded(t, tab, id)

	if status, body := f.post(c, "/api/sessions/"+id+"/purpose", map[string]any{"text": strings.Repeat("a", 201)}); status != http.StatusBadRequest {
		t.Errorf("201 characters: status %d (%v), want 400", status, body)
	}
	if status, body := f.post(c, "/api/sessions/nosuch/purpose", map[string]any{"text": "x"}); status != http.StatusNotFound {
		t.Errorf("unknown Session: status %d (%v), want 404", status, body)
	}
	if text, _ := purposeOf(t, f, c, id); text != nil {
		t.Errorf("purpose = %v, want none: the long one was refused", text)
	}
}

func TestEachSessionKeepsItsPurposeAcrossARestart(t *testing.T) {
	t.Parallel()
	repo := loginSpecRepo(t)
	f := startFhWithAgent(t, script{})
	c := f.authorisedClient()
	f.addProject(c, repo)
	tab := f.connectTab(c)
	ticket := f.startSession(c, map[string]any{"project": repo, "branch": "2-login-form", "agent": "claude",
		"link": map[string]any{"feature": "1", "ticket": "2"}})
	waitState(t, tab, ticket, "idle")
	idea := f.startSession(c, map[string]any{"project": repo, "agent": "claude", "idea": "Dark mode"})
	waitEnded(t, tab, idea)
	edited := f.startSession(c, map[string]any{"project": repo, "branch": "try", "agent": "claude"})
	waitState(t, tab, edited, "idle")
	setPurpose(t, f, c, edited, "Try the new parser")

	f.stop()
	restarted := startFhWith(t, f.opts)
	rc := restarted.authorisedClient()

	for id, want := range map[string][2]string{
		ticket: {"Ticket #2: Login form (with OAuth!)", "ticket"},
		idea:   {"Dark mode", "idea"},
		edited: {"Try the new parser", "user"},
	} {
		if text, source := purposeOf(t, restarted, rc, id); text != want[0] || source != want[1] {
			t.Errorf("after a restart purpose, source = %v, %v; want %v", text, source, want)
		}
	}
}

func TestAUsersPurposeStaysWhenTheTicketsTitleOrTheSessionsTitleChanges(t *testing.T) {
	t.Parallel()
	repo := githubRepo(t)
	issues := func(form, cookie string) []ghIssue {
		return []ghIssue{
			{Number: 1, Title: "Spec: Login", State: "OPEN", SubIssues: []int{2, 3}},
			{Number: 2, Title: form, State: "OPEN", Labels: ready, Parent: 1},
			{Number: 3, Title: cookie, State: "OPEN", Labels: ready, Parent: 1},
		}
	}
	g := newFakeGh(t, issues("Login form", "Cookie"), nil, true)
	f := startFhWithAgent(t, script{"default": []any{map[string]any{"title": "Fix the login page"}}})
	c := f.authorisedClient()
	f.addProject(c, repo)
	tab := f.connectTab(c)
	edited := f.startSession(c, map[string]any{"project": repo, "branch": "2-login-form", "agent": "claude",
		"link": map[string]any{"feature": "1", "ticket": "2"}})
	waitState(t, tab, edited, "idle")
	// The second Session shows that a Purpose from a Ticket does follow the
	// Ticket's title, so only the user's edit keeps the first one.
	follows := f.startSession(c, map[string]any{"project": repo, "branch": "3-cookie", "agent": "claude",
		"link": map[string]any{"feature": "1", "ticket": "3"}})
	waitState(t, tab, follows, "idle")
	setPurpose(t, f, c, edited, "Make the login form work")
	waitPurpose(t, tab, edited, "Make the login form work")

	g.setIssues(issues("Sign-in form", "Session cookie"))
	boardRefresh(t, f, c, repo)

	waitPurpose(t, tab, follows, "Ticket #3: Session cookie")
	if text, source := purposeOf(t, f, c, edited); text != "Make the login form work" || source != "user" {
		t.Errorf("after the Ticket's title changed: purpose, source = %v, %v; want the user's edit", text, source)
	}

	if status, body := f.post(c, "/api/sessions/"+edited+"/prompt", map[string]any{"text": "name it"}); status != http.StatusAccepted {
		t.Fatalf("prompt: status %d (%v)", status, body)
	}
	sum := waitFor(t, tab, edited, "the Agent's title", func(s map[string]any) bool { return s["title"] == "Fix the login page" })
	if sum["purpose"] != "Make the login form work" {
		t.Errorf("after the Agent set a title: purpose = %v, want the user's edit", sum["purpose"])
	}
}

func TestAnEmptyPurposeTakesTheUsersEditBack(t *testing.T) {
	t.Parallel()
	repo := loginSpecRepo(t)
	f := startFhWithAgent(t, script{})
	c := f.authorisedClient()
	f.addProject(c, repo)
	tab := f.connectTab(c)
	idea := f.startSession(c, map[string]any{"project": repo, "agent": "claude", "idea": "Dark mode"})
	waitEnded(t, tab, idea)
	ticket := f.startSession(c, map[string]any{"project": repo, "branch": "2-login-form", "agent": "claude",
		"link": map[string]any{"feature": "1", "ticket": "2"}})
	waitState(t, tab, ticket, "idle")
	setPurpose(t, f, c, idea, "Night colours")
	setPurpose(t, f, c, ticket, "My own words")

	setPurpose(t, f, c, idea, " ")
	setPurpose(t, f, c, ticket, "")

	if text, source := purposeOf(t, f, c, idea); text != "Dark mode" || source != "idea" {
		t.Errorf("Idea Session: purpose, source = %v, %v; want the Idea's name again", text, source)
	}
	boardRefresh(t, f, c, repo)
	if text, source := purposeOf(t, f, c, ticket); text != "Ticket #2: Login form (with OAuth!)" || source != "ticket" {
		t.Errorf("Ticket Session after the next board read: purpose, source = %v, %v; want the Ticket again", text, source)
	}
}
