package app_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// A Session started with only a prompt gets a Purpose derived from that
// prompt by the classifier command (#573).

// purposeAnswer is what the fake classifier prints for a call that derives
// a Purpose and answers text, a JSON string body. printf, because the sh of
// macOS has an echo that turns \n into a line break, which JSON refuses.
func purposeAnswer(text string) string {
	return `printf '%s\n' '{"is_error":false,"result":"` + text + `","total_cost_usd":0.0002,"usage":{"input_tokens":50,"output_tokens":6}}'`
}

// startFhDeriving starts fh with the fake Agent running s and a fake
// classifier command. A turn-end call answers done; any other call, which
// is the one that derives a Purpose, runs body after it has appended a line
// to the file calls returns, so a test can count them.
func startFhDeriving(t *testing.T, s script, body string) (f *fh, calls string) {
	t.Helper()
	dir := t.TempDir()
	raw, err := json.Marshal(s)
	if err != nil {
		t.Fatal(err)
	}
	calls = filepath.Join(dir, "purpose-calls")
	classifier := filepath.Join(dir, "fake-classifier")
	// The instruction is the last argument (classify.Command).
	writeFile(t, classifier, "#!/bin/sh\ncat >/dev/null\nfor a in \"$@\"; do instruction=$a; done\n"+
		"case \"$instruction\" in\n"+
		"  *\"end of its turn\"*) echo '{\"is_error\":false,\"result\":\"done\",\"total_cost_usd\":0,\"usage\":{}}' ;;\n"+
		"  *) echo x >>"+calls+"\n"+body+" ;;\n"+
		"esac\n")
	if err := os.Chmod(classifier, 0o755); err != nil {
		t.Fatal(err)
	}
	writeConfig(t, dir, fmt.Sprintf("[agents.claude]\ncommand = [%q]\nenv = { FH_FAKE_SCRIPT = %q }\n\n"+
		"[classifier]\nname = \"fake\"\ncommand = [%q]\n", fakeAgentBin, raw, classifier))
	return startFhWith(t, appOptions(dir)), calls
}

// purposeCalls are the recorded classifier calls of kind "purpose" in
// fh's folder dir, oldest first.
func purposeCalls(t *testing.T, dir string) []map[string]any {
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
		if json.Unmarshal([]byte(ln), &rec) == nil && rec.Call != nil && rec.Call["kind"] == "purpose" {
			out = append(out, rec.Call)
		}
	}
	return out
}

// waitPurposeCalls waits until fh in dir has recorded n calls of kind
// "purpose" and returns them.
func waitPurposeCalls(t *testing.T, dir string, n int) []map[string]any {
	t.Helper()
	tick := time.NewTicker(20 * time.Millisecond)
	defer tick.Stop()
	deadline := time.After(waitBudget)
	for {
		if got := purposeCalls(t, dir); len(got) >= n {
			return got
		}
		select {
		case <-tick.C:
		case <-deadline:
			t.Fatalf("fh recorded %d calls that derive a Purpose, want %d", len(purposeCalls(t, dir)), n)
		}
	}
}

// countLines is how many lines file has; 0 when it doesn't exist.
func countLines(t *testing.T, file string) int {
	t.Helper()
	data, err := os.ReadFile(file)
	if os.IsNotExist(err) {
		return 0
	}
	if err != nil {
		t.Fatal(err)
	}
	return strings.Count(string(data), "\n")
}

func TestASessionStartedWithOnlyAPromptGetsAPurposeDerivedFromIt(t *testing.T) {
	t.Parallel()
	f, _ := startFhDeriving(t, script{}, purposeAnswer("Tidy the README"))
	_, tab, id, _ := newSessionIn(t, f, "please tidy up the readme, it is a mess")

	if sum := waitPurpose(t, tab, id, "Tidy the README"); sum["purposeSource"] != "derived" {
		t.Errorf("source = %v, want derived", sum["purposeSource"])
	}
	rec := waitPurposeCalls(t, f.opts.Dir, 1)[0]
	if rec["session"] != id || rec["message"] != "please tidy up the readme, it is a mess" ||
		rec["latencyMs"].(float64) <= 0 || rec["costUsd"] != 0.0002 {
		t.Errorf("record %v, want the Session's prompt, measured, with its cost", rec)
	}
}

// gated is a classifier body that answers text once file gate exists.
func gated(gate, text string) string {
	return "while [ ! -e " + gate + " ]; do sleep 0.05; done\n" + purposeAnswer(text)
}

// waitCallStarted waits until the fake classifier has started n calls that
// derive a Purpose.
func waitCallStarted(t *testing.T, calls string, n int) {
	t.Helper()
	tick := time.NewTicker(20 * time.Millisecond)
	defer tick.Stop()
	deadline := time.After(waitBudget)
	for countLines(t, calls) < n {
		select {
		case <-tick.C:
		case <-deadline:
			t.Fatalf("the classifier started %d calls that derive a Purpose, want %d", countLines(t, calls), n)
		}
	}
}

func TestTheFirstTurnDoesNotWaitForTheDerivedPurpose(t *testing.T) {
	t.Parallel()
	gate := filepath.Join(t.TempDir(), "gate")
	f, _ := startFhDeriving(t, script{}, gated(gate, "Tidy the README"))
	c, tab, id, _ := newSessionIn(t, f, "please tidy up the readme")

	waitEnded(t, tab, id)
	if text, _ := purposeOf(t, f, c, id); text != nil {
		t.Errorf("purpose = %v before the classifier answered, want none", text)
	}

	writeFile(t, gate, "")
	waitPurpose(t, tab, id, "Tidy the README")
}

func TestAPurposeTheUserTypedBeforeTheDerivedLineArrivedIsKept(t *testing.T) {
	t.Parallel()
	gate := filepath.Join(t.TempDir(), "gate")
	f, calls := startFhDeriving(t, script{}, gated(gate, "Tidy the README"))
	c, tab, id, _ := newSessionIn(t, f, "please tidy up the readme")
	waitCallStarted(t, calls, 1)

	setPurpose(t, f, c, id, "Rewrite the README for new users")
	waitPurpose(t, tab, id, "Rewrite the README for new users")
	writeFile(t, gate, "")
	waitPurposeCalls(t, f.opts.Dir, 1)
	// Close waits for the call's goroutine, so the derived line, had it
	// replaced the user's, would be saved by now.
	f.stop()

	restarted := startFhWith(t, f.opts)
	if text, source := purposeOf(t, restarted, restarted.authorisedClient(), id); text != "Rewrite the README for new users" || source != "user" {
		t.Errorf("purpose, source = %v, %v; want the user's", text, source)
	}
}

func TestWhenTheClassifierFailsTheSessionHasNoPurpose(t *testing.T) {
	t.Parallel()
	for name, body := range map[string]string{
		"it fails":           "echo 'not logged in' >&2; exit 1",
		"it answers nothing": purposeAnswer(" "),
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f, _ := startFhDeriving(t, script{}, body)
			_, tab, id, _ := newSessionIn(t, f, "please tidy up the readme")
			waitEnded(t, tab, id)

			if rec := waitPurposeCalls(t, f.opts.Dir, 1)[0]; rec["verdict"] != "unsure" {
				t.Errorf("record %v, want an unsure call", rec)
			}
			f.stop() // waits for the call's goroutine
			restarted := startFhWith(t, f.opts)
			if text, source := purposeOf(t, restarted, restarted.authorisedClient(), id); text != nil || source != nil {
				t.Errorf("purpose, source = %v, %v; want none", text, source)
			}
		})
	}
}

// #573: without a [classifier] table no Purpose is derived. The turn-end
// call falls back to claude -p; a Purpose call must not, or every Loose
// Session would send its first prompt to the user's Claude login.
func TestWithoutAClassifierTableNoPurposeIsDerived(t *testing.T) {
	t.Parallel()
	f := startFhWithAgent(t, script{})
	c, tab, id, _ := newSessionIn(t, f, "please tidy up the readme")
	waitEnded(t, tab, id)
	if status, body := f.prompt(c, id, "and the changelog"); status != http.StatusAccepted {
		t.Fatalf("prompt: status %d (%v)", status, body)
	}
	waitTurn(t, tab, id)
	f.stop() // waits for any call's goroutine

	if calls := purposeCalls(t, f.opts.Dir); len(calls) != 0 {
		t.Errorf("records %v, want no call that derives a Purpose", calls)
	}
}

// A slash command says nothing about what the Session is for: the Purpose
// comes from the first message that is no slash command.
func TestASlashCommandDoesNotBecomeThePurpose(t *testing.T) {
	t.Parallel()
	f, calls := startFhDeriving(t, script{}, purposeAnswer("Fix the login bug"))
	c, tab, id, _ := newSessionIn(t, f, "/compact")

	waitEnded(t, tab, id)
	if status, body := f.prompt(c, id, "/review"); status != http.StatusAccepted {
		t.Fatalf("prompt: status %d (%v)", status, body)
	}
	waitTurn(t, tab, id)
	if status, body := f.prompt(c, id, "the login page throws on submit, fix it"); status != http.StatusAccepted {
		t.Fatalf("prompt: status %d (%v)", status, body)
	}
	waitPurpose(t, tab, id, "Fix the login bug")
	f.stop() // waits for any call's goroutine

	if n := countLines(t, calls); n != 1 {
		t.Errorf("%d calls derived a Purpose, want 1: the slash commands make none", n)
	}
	if rec := purposeCalls(t, f.opts.Dir)[0]; rec["message"] != "the login page throws on submit, fix it" {
		t.Errorf("record %v, want the first message that is no slash command", rec)
	}
}

func TestADerivedPurposeIsOneLineAndCut(t *testing.T) {
	t.Parallel()
	answer := `\n  Rename   the config file and move every reader of it to the new name so nothing breaks anywhere\nSecond line`
	f, _ := startFhDeriving(t, script{}, purposeAnswer(answer))
	_, tab, id, _ := newSessionIn(t, f, "rename the config file")

	waitPurpose(t, tab, id, "Rename the config file and move every reader of it to the new name so nothing b…")
}

func TestASessionStartedWithoutAPromptGetsItsPurposeFromTheFirstMessage(t *testing.T) {
	t.Parallel()
	f, calls := startFhDeriving(t, script{}, purposeAnswer("Fix the login bug"))
	c, tab, id, _ := newSessionIn(t, f, "")

	for _, text := range []string{"the login page throws on submit, fix it", "and add a test"} {
		if status, body := f.post(c, "/api/sessions/"+id+"/prompt", map[string]any{"text": text}); status != http.StatusAccepted {
			t.Fatalf("prompt: status %d (%v)", status, body)
		}
		waitPurpose(t, tab, id, "Fix the login bug")
	}
	if rec := waitPurposeCalls(t, f.opts.Dir, 1)[0]; rec["message"] != "the login page throws on submit, fix it" {
		t.Errorf("record %v, want the first message", rec)
	}
	f.stop() // waits for any call's goroutine
	if n := countLines(t, calls); n != 1 {
		t.Errorf("%d calls derived a Purpose, want 1: only the first message counts", n)
	}
}

func TestASessionWithATicketASpecOrAnIdeaMakesNoCallForAPurpose(t *testing.T) {
	t.Parallel()
	repo := loginSpecRepo(t)
	f, calls := startFhDeriving(t, script{}, purposeAnswer("Something else"))
	c := f.authorisedClient()
	f.addProject(c, repo)
	tab := f.connectTab(c)
	for _, req := range []map[string]any{
		{"branch": "2-login-form", "link": map[string]any{"feature": "1", "ticket": "2"}},
		{"branch": "1-spec-login", "link": map[string]any{"feature": "1"}},
		{"idea": "Dark mode"},
	} {
		req["project"], req["agent"], req["prompt"] = repo, "claude", "build it"
		waitEnded(t, tab, f.startSession(c, req))
	}
	// A Session with only a prompt, started last, shows the classifier is
	// asked at all.
	loose := f.startSession(c, map[string]any{"project": repo, "branch": "try", "agent": "claude", "prompt": "try it"})
	waitPurpose(t, tab, loose, "Something else")
	f.stop()

	if n := countLines(t, calls); n != 1 {
		t.Errorf("%d calls derived a Purpose, want 1: only the Session without a Ticket, Spec or Idea", n)
	}
}
