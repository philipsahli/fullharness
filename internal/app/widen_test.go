package app_test

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
)

// Do it here widens the Purpose (#575): fh sends the refused message and
// derives, in the background, one line that covers the old Purpose and the
// message, so the next message on that topic is in scope.

// doItHere clicks Do it here on Session id's refused message.
func (f *fh) doItHere(c *http.Client, id, refused string) {
	f.t.Helper()
	if status, body := f.refusedAction(c, id, refused, "do-it-here"); status != http.StatusAccepted {
		f.t.Fatalf("do it here: status %d (%v), want 202", status, body)
	}
}

// waitWidenedAndEnded waits until Session id's field ("purpose" or
// "purposeAddition") is want and the turn Do it here started has ended:
// the widened line and the turn's end arrive in either order.
func waitWidenedAndEnded(t *testing.T, tab *websocket.Conn, id, field, want string) map[string]any {
	t.Helper()
	return waitFor(t, tab, id, field+" "+want+" with the turn ended", func(s map[string]any) bool {
		return s[field] == want && s["state"] == "waiting" && s["waiting"] == "turn"
	})
}

func TestDoItHereWidensThePurposeAndTheNextMessageOnThatTopicIsSent(t *testing.T) {
	t.Parallel()
	f, _ := startFhChecking(t, script{"default": []any{map[string]any{"say": "ok"}}}, "scope_check = true")
	c, tab, id := idleWithPurpose(t, f)

	f.doItHere(c, id, f.refuse(c, id, "[out] fix the billing page"))

	sum := waitWidenedAndEnded(t, tab, id, "purpose", "Tidy the README and fix the billing page")
	if sum["purposeSource"] != "widened" {
		t.Errorf("source = %v, want widened", sum["purposeSource"])
	}
	second := "[out] and the billing page's footer"
	if status, body := f.prompt(c, id, second); status != http.StatusAccepted {
		t.Fatalf("second message: status %d (%v), want 202: the widened Purpose covers billing", status, body)
	}
	waitTurn(t, tab, id)
	if got := userTexts(f.transcript(c, id)); !slices.Equal(got, []string{"[out] fix the billing page", second}) {
		t.Errorf("user turns %q, want both messages delivered", got)
	}
}

func TestATicketsSessionKeepsItsPurposeAndGetsTheWideningAsAnAddition(t *testing.T) {
	t.Parallel()
	repo := loginSpecRepo(t)
	f, _ := startFhChecking(t, script{"default": []any{map[string]any{"say": "ok"}}}, "scope_check = true")
	c := f.authorisedClient()
	f.addProject(c, repo)
	tab := f.connectTab(c)
	id := f.startSession(c, map[string]any{"project": repo, "branch": "2-login-form", "agent": "claude",
		"link": map[string]any{"feature": "1", "ticket": "2"}})
	waitState(t, tab, id, "idle")
	ticket := "Ticket #2: Login form (with OAuth!)"

	f.doItHere(c, id, f.refuse(c, id, "[out] fix the billing page"))
	sum := waitWidenedAndEnded(t, tab, id, "purposeAddition", "Fix the billing page")
	if sum["purpose"] != ticket || sum["purposeSource"] != "ticket" {
		t.Errorf("purpose, source = %v, %v; want the Ticket's, unchanged", sum["purpose"], sum["purposeSource"])
	}

	// The Scope check reads the Ticket and the addition.
	if status, body := f.prompt(c, id, "[out] and the billing page's footer"); status != http.StatusAccepted {
		t.Fatalf("second message: status %d (%v), want 202: the addition covers billing", status, body)
	}
	recs := scopeRecords(t, f.opts.Dir)
	msg, _ := recs[len(recs)-1]["message"].(string)
	for _, part := range []string{ticket, "Fix the billing page"} {
		if !strings.Contains(msg, part) {
			t.Errorf("the check read %q, which lacks %q", msg, part)
		}
	}
	waitTurn(t, tab, id)

	f.stop()
	restarted := startFhWith(t, f.opts)
	rc := restarted.authorisedClient()
	if s := summaryOf(t, restarted, rc, id); s["purpose"] != ticket || s["purposeAddition"] != "Fix the billing page" {
		t.Errorf("after a restart purpose, addition = %v, %v; want both kept", s["purpose"], s["purposeAddition"])
	}

	// The user edits the addition; an empty one removes it.
	for _, text := range []string{"Fix the billing page and its footer", ""} {
		if status, body := restarted.post(rc, "/api/sessions/"+id+"/purpose-addition", map[string]any{"text": text}); status != http.StatusNoContent {
			t.Fatalf("edit the addition: status %d (%v)", status, body)
		}
		want := any(text)
		if text == "" {
			want = nil // omitted from the JSON
		}
		if s := summaryOf(t, restarted, rc, id); s["purposeAddition"] != want || s["purpose"] != ticket {
			t.Errorf("after editing to %q: purpose, addition = %v, %v", text, s["purpose"], s["purposeAddition"])
		}
	}
}

// summaryOf is Session id's summary in GET /api/state.
func summaryOf(t *testing.T, f *fh, c *http.Client, id string) map[string]any {
	t.Helper()
	for _, s := range objects(t, f.state(c), "sessions") {
		if s["id"] == id {
			return s
		}
	}
	t.Fatalf("no Session %s in the state", id)
	return nil
}

func TestTheMessageDoesNotWaitForTheWidenedPurpose(t *testing.T) {
	t.Parallel()
	f, _ := startFhChecking(t, script{"default": []any{map[string]any{"say": "ok"}}}, "scope_check = true")
	c, tab, id := idleWithPurpose(t, f)
	text := "[out][widen-slow] fix the billing page"

	f.doItHere(c, id, f.refuse(c, id, text))
	waitTurn(t, tab, id)
	if got := userTexts(f.transcript(c, id)); !slices.Equal(got, []string{text}) {
		t.Errorf("user turns %q, want the message delivered while the Purpose is widened", got)
	}
	if purpose, _ := purposeOf(t, f, c, id); purpose != "Tidy the README" {
		t.Errorf("purpose = %v before the classifier answered, want the old one", purpose)
	}

	writeFile(t, filepath.Join(f.opts.Dir, "widen-gate"), "")
	waitPurpose(t, tab, id, "Tidy the README and fix the billing page")
}

// widenCalls are fh's recorded classifier calls of kind "widen" in its
// folder dir, oldest first.
func widenCalls(t *testing.T, dir string) []map[string]any {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(dir, "classifier.jsonl"))
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		t.Fatal(err)
	}
	var out []map[string]any
	for ln := range strings.SplitSeq(strings.TrimSpace(string(data)), "\n") {
		var rec struct {
			Call map[string]any `json:"call"`
		}
		if json.Unmarshal([]byte(ln), &rec) == nil && rec.Call != nil && rec.Call["kind"] == "widen" {
			out = append(out, rec.Call)
		}
	}
	return out
}

// waitWidenCall waits until fh in dir has recorded a call of kind "widen"
// and returns the first. fh's Close abandons a call still running, without
// a record, so a test waits for it before a restart.
func waitWidenCall(t *testing.T, dir string) map[string]any {
	t.Helper()
	tick := time.NewTicker(20 * time.Millisecond)
	defer tick.Stop()
	deadline := time.After(waitBudget)
	for {
		if got := widenCalls(t, dir); len(got) > 0 {
			return got[0]
		}
		select {
		case <-tick.C:
		case <-deadline:
			t.Fatal("fh recorded no call that widens a Purpose")
		}
	}
}

func TestWhenTheWideningFailsTheMessageIsSentAndThePurposeStays(t *testing.T) {
	t.Parallel()
	f, _ := startFhChecking(t, script{"default": []any{map[string]any{"say": "ok"}}}, "scope_check = true")
	c, tab, id := idleWithPurpose(t, f)
	text := "[out][widen-fail] fix the billing page"

	f.doItHere(c, id, f.refuse(c, id, text))
	waitTurn(t, tab, id)
	if got := userTexts(f.transcript(c, id)); !slices.Equal(got, []string{text}) {
		t.Errorf("user turns %q, want the message delivered", got)
	}
	if rec := waitWidenCall(t, f.opts.Dir); rec["verdict"] != "unsure" || rec["session"] != id {
		t.Errorf("widen record %v, want the Session's failed call", rec)
	}
	// Close waits for the call's goroutine, so a widened line would be saved
	// by now.
	f.stop()
	restarted := startFhWith(t, f.opts)
	if purpose, source := purposeOf(t, restarted, restarted.authorisedClient(), id); purpose != "Tidy the README" || source != "user" {
		t.Errorf("purpose, source = %v, %v; want the old Purpose", purpose, source)
	}
}

func TestTheUsersEditOfAWidenedPurposeIsKeptAcrossARestart(t *testing.T) {
	t.Parallel()
	f, _ := startFhChecking(t, script{"default": []any{map[string]any{"say": "ok"}}}, "scope_check = true")
	c, tab, id := idleWithPurpose(t, f)
	f.doItHere(c, id, f.refuse(c, id, "[out] fix the billing page"))
	waitWidenedAndEnded(t, tab, id, "purpose", "Tidy the README and fix the billing page")

	f.stop()
	restarted := startFhWith(t, f.opts)
	rc := restarted.authorisedClient()
	if purpose, source := purposeOf(t, restarted, rc, id); purpose != "Tidy the README and fix the billing page" || source != "widened" {
		t.Errorf("after a restart purpose, source = %v, %v; want the widened one", purpose, source)
	}

	setPurpose(t, restarted, rc, id, "Tidy the README and the billing docs")
	restarted.stop()
	again := startFhWith(t, f.opts)
	if purpose, source := purposeOf(t, again, again.authorisedClient(), id); purpose != "Tidy the README and the billing docs" || source != "user" {
		t.Errorf("after the edit and a restart purpose, source = %v, %v; want the user's", purpose, source)
	}
}
