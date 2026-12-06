package app_test

import (
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/coder/websocket"
)

// A Session with a Feature has the whole Feature as scope (#578): the
// Spec's title and all its Tickets' titles.

// titleArm is a Scope check case arm that decides from the scope it gets:
// a message that is found in the scope is in, any other is out. A test
// sends a Ticket's title as the message.
const titleArm = `  *"belongs to the work"*)
    scope=$(printf '%s\n' "$input" | sed -n '/^Scope:$/,/^The agent.s last message:$/p')
    msg=$(printf '%s\n' "$input" | sed -n '/^The user.s new message:$/,$p' | sed 1d)
    case "$scope" in
      *"$msg"*) answer 'in - names a title in the scope' ;;
      *) answer 'out - names no title in the scope' ;;
    esac
    exit 0 ;;
`

// featureScopeRepo is a Project with two Features. Login has an open
// Ticket, a second open one and a closed one; Search has one Ticket.
func featureScopeRepo(t *testing.T) string {
	t.Helper()
	repo := realPath(t, newRepo(t, t.TempDir(), "shop"))
	scratch(t, repo, "login/spec.md", "# Login\n")
	scratch(t, repo, "login/issues/01-form.md", ticket("01", "Login form", "ready-for-agent", "None"))
	scratch(t, repo, "login/issues/02-remember.md", ticket("02", "Remember me", "ready-for-agent", "None"))
	scratch(t, repo, "login/issues/03-rules.md", ticket("03", "Password rules", "done", "None"))
	scratch(t, repo, "search/spec.md", "# Search\n")
	scratch(t, repo, "search/issues/01-box.md", ticket("01", "Search box", "ready-for-agent", "None"))
	return repo
}

// startFhByTitle starts fh with the Scope check on and the fake classifier
// deciding by titleArm, and adds repo.
func startFhByTitle(t *testing.T, repo string) (*fh, *http.Client, *websocket.Conn) {
	t.Helper()
	dir := t.TempDir()
	f := startFhClassifying(t, dir, script{"default": []any{map[string]any{"say": "ok"}}}, "scope_check = true",
		fakeClassifierWith(t, dir, titleArm))
	c := f.authorisedClient()
	f.addProject(c, repo)
	return f, c, f.connectTab(c)
}

// delivered sends text to Session id and waits for its turn: the check let
// it through.
func delivered(t *testing.T, f *fh, c *http.Client, tab *websocket.Conn, id, text string) {
	t.Helper()
	if status, body := f.prompt(c, id, text); status != http.StatusAccepted {
		t.Fatalf("prompt %q: status %d (%v), want 202: in the scope", text, status, body)
	}
	waitTurn(t, tab, id)
}

// refusedThenDismissed sends text to Session id, wants it refused, and
// dismisses it so the next message starts clean.
func refusedThenDismissed(t *testing.T, f *fh, c *http.Client, id, text string) {
	t.Helper()
	refused := f.refuse(c, id, text)
	if status, body := f.refusedAction(c, id, refused, "dismiss"); status != http.StatusOK {
		t.Fatalf("dismiss: status %d (%v)", status, body)
	}
}

// scopeOfCheck is the scope part of what the recorded check rec read.
func scopeOfCheck(rec map[string]any) string {
	msg, _ := rec["message"].(string)
	scope, _, _ := strings.Cut(msg, "The agent's last message:")
	return scope
}

func TestATicketsSessionHasItsWholeFeatureAsScope(t *testing.T) {
	t.Parallel()
	repo := featureScopeRepo(t)
	f, c, tab := startFhByTitle(t, repo)
	id := f.startSession(c, map[string]any{"project": repo, "branch": "1-form", "agent": "claude",
		"link": map[string]any{"feature": "login", "ticket": "01"}})
	waitState(t, tab, id, "idle")

	delivered(t, f, c, tab, id, "Remember me")
	delivered(t, f, c, tab, id, "Password rules")
	refusedThenDismissed(t, f, c, id, "Search box")
	// A Ticket written after the Session started counts at the next check.
	scratch(t, repo, "login/issues/04-signout.md", ticket("04", "Sign out button", "ready-for-agent", "None"))
	delivered(t, f, c, tab, id, "Sign out button")

	if got := userTexts(f.transcript(c, id)); !slices.Equal(got, []string{"Remember me", "Password rules", "Sign out button"}) {
		t.Errorf("user turns %q, want the three messages of the Feature, not Search box", got)
	}
	recs := scopeRecords(t, f.opts.Dir)
	if len(recs) != 4 {
		t.Fatalf("records %v, want 4 checks", recs)
	}
	scope := scopeOfCheck(recs[0])
	for _, part := range []string{"Login", "Login form", "Remember me", "Password rules"} {
		if !strings.Contains(scope, part) {
			t.Errorf("scope %q lacks %q: it holds the Spec and all its Tickets, open and closed", scope, part)
		}
	}
	if strings.Contains(scope, "Search") {
		t.Errorf("scope %q holds another Feature", scope)
	}
}

func TestWhenTheTrackerCannotBeReadTheScopeIsThePurposeLine(t *testing.T) {
	t.Parallel()
	repo := featureScopeRepo(t)
	f, c, tab := startFhByTitle(t, repo)
	id := f.startSession(c, map[string]any{"project": repo, "branch": "1-form", "agent": "claude",
		"link": map[string]any{"feature": "login", "ticket": "01"}})
	waitPurpose(t, tab, id, "Ticket #01: Login form")
	// fh reads no Jira: the tracker can't be read from now on.
	if err := os.MkdirAll(filepath.Join(repo, "docs", "agents"), 0o755); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(repo, "docs", "agents", "issue-tracker.md"), "# Issue tracker: Jira\n")

	refusedThenDismissed(t, f, c, id, "Remember me")
	delivered(t, f, c, tab, id, "Login form")

	recs := scopeRecords(t, f.opts.Dir)
	if len(recs) != 2 {
		t.Fatalf("records %v, want 2: the messages are still checked", recs)
	}
	if scope := scopeOfCheck(recs[0]); !strings.Contains(scope, "Ticket #01: Login form") || strings.Contains(scope, "Remember me") {
		t.Errorf("scope %q, want the Purpose line alone", scope)
	}
}

func TestAnAttachedSessionHasTheFeaturesScopeUntilDetach(t *testing.T) {
	t.Parallel()
	repo := featureScopeRepo(t)
	f, c, tab := startFhByTitle(t, repo)
	id := f.startSession(c, map[string]any{"project": repo, "branch": "tidy", "agent": "claude"})
	waitState(t, tab, id, "idle")
	setPurpose(t, f, c, id, "Tidy the notes")
	waitPurpose(t, tab, id, "Tidy the notes")

	refusedThenDismissed(t, f, c, id, "Remember me")
	if status, body := f.post(c, "/api/sessions/"+id+"/attach", map[string]any{"feature": "login"}); status != http.StatusNoContent {
		t.Fatalf("attach: status %d (%v)", status, body)
	}
	delivered(t, f, c, tab, id, "Remember me")
	if status, body := f.post(c, "/api/sessions/"+id+"/detach", nil); status != http.StatusNoContent {
		t.Fatalf("detach: status %d (%v)", status, body)
	}
	refusedThenDismissed(t, f, c, id, "Remember me")

	recs := scopeRecords(t, f.opts.Dir)
	if len(recs) != 3 {
		t.Fatalf("records %v, want 3", recs)
	}
	if scope := scopeOfCheck(recs[2]); !strings.Contains(scope, "Tidy the notes") || strings.Contains(scope, "Login") {
		t.Errorf("scope after detach %q, want the Purpose line alone", scope)
	}
}
