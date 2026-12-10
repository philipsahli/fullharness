package app_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/coder/websocket"
)

// The Scope check on the typed-message path (#574): with scope_check on, a
// message the check calls out is held back as the Session's refused
// message until the user picks Do it here or Dismiss.

// scopeArm is the fake classifier's case arm for a Scope check call. It
// answers by what the user's new message holds, so a test picks the
// verdict per message: "[out]" is out, "[unsure]" unsure, "[fail]" a
// failed call, anything else in. It reads only the part of its input after
// "The user's new message:", so a marker in the Agent's last message
// decides nothing. An "[out]" message is in once the scope names billing,
// as a Purpose Do it here widened does (#575). Each call appends a line to
// calls and its input to calls.in (see scopeInputs).
func scopeArm(calls string) string {
	return `  *"belongs to the work"*)
    echo x >>` + calls + `
    printf '%s\n` + inputEnd + `\n' "$input" >>` + calls + `.in
    msg=$(printf '%s\n' "$input" | sed -n '/^The user.s new message:$/,$p')
    scope=$(printf '%s\n' "$input" | sed -n '/^Scope:$/,/^The agent.s last message:$/p')
    case "$msg" in
      *"[out]"*) case "$scope" in
          *billing*) answer 'in - the scope covers billing' ;;
          *) answer 'out - asks about billing, not the README' ;;
        esac ;;
      *"[unsure]"*) answer 'unsure - cannot tell' ;;
      *"[fail]"*) echo 'not logged in' >&2; exit 1 ;;
      *) answer 'in - about the README' ;;
    esac
    exit 0 ;;
`
}

// answerFn is the shell function scopeArm answers with.
const answerFn = "answer() { printf '{\"is_error\":false,\"result\":\"%s\",\"total_cost_usd\":0.0003,\"usage\":{\"input_tokens\":80,\"output_tokens\":9}}\\n' \"$1\"; }\n"

// checkScope turns scope_check on in the config.toml of dir, which must
// already have a [classifier] table: without one the key checks nothing.
// The key goes first: after a [table] it would belong to that table.
func checkScope(t *testing.T, dir string) {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(dir, "config.toml"))
	if err != nil {
		t.Fatal(err)
	}
	writeConfig(t, dir, "scope_check = true\n"+string(b))
}

// widenArm is the fake classifier's case arm for the call that widens a
// Purpose after Do it here (#575). It answers the old Purpose with " and
// fix the billing page" added, or "Fix the billing page" when there was
// none. A message with "[widen-fail]" fails the call; one with
// "[widen-slow]" holds the answer until file gate exists.
func widenArm(gate string) string {
	return `  *"covers both"*)
    msg=$(printf '%s\n' "$input" | sed -n '/^The message:$/,$p')
    case "$msg" in *"[widen-fail]"*) echo 'not logged in' >&2; exit 1 ;; esac
    case "$msg" in *"[widen-slow]"*) while [ ! -e ` + gate + ` ]; do sleep 0.05; done ;; esac
    old=$(printf '%s\n' "$input" | sed -n '2p')
    if [ "$old" = "(none)" ]; then answer 'Fix the billing page'; else answer "$old and fix the billing page"; fi
    exit 0 ;;
`
}

// fakeClassifier writes a fake classifier command to dir that answers a
// turn-end call done, a Scope check as scopeArm says, a widening as
// widenArm says with gate dir/widen-gate, and fails every other call. It
// returns the command and the file that counts Scope checks.
func fakeClassifier(t *testing.T, dir string) (command, calls string) {
	t.Helper()
	calls = filepath.Join(dir, "scope-calls")
	return fakeClassifierWith(t, dir, scopeArm(calls)), calls
}

// fakeClassifierWith is fakeClassifier with arm as the Scope check's case
// arm; the widening still answers as widenArm says.
func fakeClassifierWith(t *testing.T, dir, arm string) (command string) {
	t.Helper()
	command = filepath.Join(dir, "fake-classifier")
	// The instruction is the last argument (classify.Command).
	writeFile(t, command, "#!/bin/sh\ninput=$(cat)\nfor a in \"$@\"; do instruction=$a; done\n"+answerFn+
		"case \"$instruction\" in\n"+
		"  *\"end of its turn\"*) answer done ;;\n"+
		arm+
		widenArm(filepath.Join(dir, "widen-gate"))+
		"  *) exit 1 ;;\n"+
		"esac\n")
	if err := os.Chmod(command, 0o755); err != nil {
		t.Fatal(err)
	}
	return command
}

// startFhChecking starts fh with the fake Agent running s and the fake
// classifier; scope is the config line that sets scope_check, or "".
func startFhChecking(t *testing.T, s script, scope string) (f *fh, calls string) {
	t.Helper()
	dir := t.TempDir()
	command, calls := fakeClassifier(t, dir)
	return startFhClassifying(t, dir, s, scope, command), calls
}

// startFhClassifying starts fh in dir with the fake Agent running s and
// classifier command; scope is the config line that sets scope_check.
func startFhClassifying(t *testing.T, dir string, s script, scope, command string) *fh {
	t.Helper()
	raw, err := json.Marshal(s)
	if err != nil {
		t.Fatal(err)
	}
	writeConfig(t, dir, fmt.Sprintf("%s\n[agents.claude]\ncommand = [%q]\nenv = { FH_FAKE_SCRIPT = %q }\n\n"+
		"[classifier]\nname = \"fake\"\ncommand = [%q]\n", scope, fakeAgentBin, raw, command))
	return startFhWith(t, appOptions(dir))
}

// idleWithPurpose starts a Session without a prompt in fh, gives it a
// Purpose the user typed, and waits until it is Idle.
func idleWithPurpose(t *testing.T, f *fh) (c *http.Client, tab *websocket.Conn, id string) {
	t.Helper()
	c, tab, id, _ = newSessionIn(t, f, "")
	setPurpose(t, f, c, id, "Tidy the README")
	waitPurpose(t, tab, id, "Tidy the README")
	return c, tab, id
}

// prompt sends text the way the composer does and returns the status and
// body.
func (f *fh) prompt(c *http.Client, id, text string) (int, map[string]any) {
	f.t.Helper()
	return f.post(c, "/api/sessions/"+id+"/prompt", map[string]any{"text": text})
}

// refusedOf is Session id's refused message in GET /api/state, or nil.
func refusedOf(t *testing.T, f *fh, c *http.Client, id string) map[string]any {
	t.Helper()
	for _, s := range objects(t, f.state(c), "sessions") {
		if s["id"] == id {
			r, _ := s["refused"].(map[string]any)
			return r
		}
	}
	t.Fatalf("no Session %s in the state", id)
	return nil
}

func TestAMessageOutsideThePurposeIsHeldBackAsARefusedMessage(t *testing.T) {
	t.Parallel()
	f, _ := startFhChecking(t, script{"default": []any{map[string]any{"say": "ok"}}}, "scope_check = true")
	c, _, id := idleWithPurpose(t, f)

	status, body := f.prompt(c, id, "[out] fix the billing page")
	if status != http.StatusOK {
		t.Fatalf("prompt: status %d (%v), want 200 with the refused message", status, body)
	}
	r := refusedOf(t, f, c, id)
	if r == nil || r["text"] != "[out] fix the billing page" || r["reason"] != "asks about billing, not the README" || r["id"] == "" {
		t.Errorf("refused = %v, want the text and the check's reason", r)
	}
	if got := userTexts(f.transcript(c, id)); len(got) != 0 {
		t.Errorf("user turns %v, want none: a refused message is not delivered", got)
	}
	if q := f.sessionDetail(c, id)["queued"]; q != nil {
		t.Errorf("queued = %v, want none: a refused message is not queued", q)
	}
}

// scopeRecords are fh's recorded Scope check calls in its folder dir,
// oldest first, each with "button" set from the button lines after it.
func scopeRecords(t *testing.T, dir string) []map[string]any {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(dir, "classifier.jsonl"))
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		t.Fatal(err)
	}
	var out []map[string]any
	byID := map[string]map[string]any{}
	for ln := range strings.SplitSeq(strings.TrimSpace(string(data)), "\n") {
		var rec struct {
			Kind   string         `json:"kind"`
			Call   map[string]any `json:"call"`
			Of     string         `json:"of"`
			Button string         `json:"button"`
		}
		if json.Unmarshal([]byte(ln), &rec) != nil {
			continue
		}
		switch {
		case rec.Call != nil && rec.Call["kind"] == "scope":
			out = append(out, rec.Call)
			byID[rec.Call["id"].(string)] = rec.Call
		case rec.Kind == "button" && byID[rec.Of] != nil:
			byID[rec.Of]["button"] = rec.Button
		}
	}
	return out
}

// refusedAction clicks a button on Session id's refused message.
func (f *fh) refusedAction(c *http.Client, id, refused, action string) (int, map[string]any) {
	f.t.Helper()
	return f.post(c, "/api/sessions/"+id+"/refused", map[string]any{"id": refused, "action": action})
}

// refuse sends text, which the fake classifier calls out, and returns the
// refused message's ID.
func (f *fh) refuse(c *http.Client, id, text string) string {
	f.t.Helper()
	status, body := f.prompt(c, id, text)
	r, _ := body["refused"].(map[string]any)
	if status != http.StatusOK || r == nil {
		f.t.Fatalf("prompt %q: status %d (%v), want it refused", text, status, body)
	}
	return r["id"].(string)
}

func TestDoItHereSendsTheRefusedMessageAsTypedAndRecordsTheButton(t *testing.T) {
	t.Parallel()
	f, _ := startFhChecking(t, script{"default": []any{map[string]any{"say": "ok"}}}, "scope_check = true")
	c, tab, id := idleWithPurpose(t, f)
	text := "[out] fix the billing page\n\n  and its footer "
	refused := f.refuse(c, id, text)

	if status, body := f.refusedAction(c, id, refused, "do-it-here"); status != http.StatusAccepted {
		t.Fatalf("do it here: status %d (%v), want 202", status, body)
	}
	waitTurn(t, tab, id)

	if got := userTexts(f.transcript(c, id)); !slices.Equal(got, []string{text}) {
		t.Errorf("user turns %q, want the message exactly as typed", got)
	}
	if r := refusedOf(t, f, c, id); r != nil {
		t.Errorf("refused = %v after Do it here, want none", r)
	}
	recs := scopeRecords(t, f.opts.Dir)
	if len(recs) != 1 || recs[0]["verdict"] != "out" || recs[0]["button"] != "do-it-here" ||
		recs[0]["latencyMs"].(float64) <= 0 || recs[0]["costUsd"] != 0.0003 || recs[0]["id"] != refused {
		t.Errorf("records %v, want one out check, measured, with its cost and the button", recs)
	}
}

func TestDismissGivesTheTextBackAndRemovesTheRefusedMessage(t *testing.T) {
	t.Parallel()
	f, _ := startFhChecking(t, script{"default": []any{map[string]any{"say": "ok"}}}, "scope_check = true")
	c, _, id := idleWithPurpose(t, f)
	refused := f.refuse(c, id, "[out] fix the billing page")

	status, body := f.refusedAction(c, id, refused, "dismiss")
	if status != http.StatusOK || body["text"] != "[out] fix the billing page" {
		t.Fatalf("dismiss: status %d (%v), want 200 with the text", status, body)
	}
	if r := refusedOf(t, f, c, id); r != nil {
		t.Errorf("refused = %v after Dismiss, want none", r)
	}
	if got := userTexts(f.transcript(c, id)); len(got) != 0 {
		t.Errorf("user turns %v, want none", got)
	}
	if recs := scopeRecords(t, f.opts.Dir); len(recs) != 1 || recs[0]["button"] != "dismiss" {
		t.Errorf("records %v, want the check with button dismiss", recs)
	}
	// Another tab that clicks late finds nothing to act on.
	if status, _ := f.refusedAction(c, id, refused, "do-it-here"); status != http.StatusConflict {
		t.Errorf("a second click: status %d, want 409", status)
	}
}

func TestARefusedMessageShowsInEveryTabAndAfterAReload(t *testing.T) {
	t.Parallel()
	f, _ := startFhChecking(t, script{"default": []any{map[string]any{"say": "ok"}}}, "scope_check = true")
	c, tab, id := idleWithPurpose(t, f)
	other := f.connectTab(c)

	f.refuse(c, id, "[out] fix the billing page")

	for name, conn := range map[string]*websocket.Conn{"the first tab": tab, "the second tab": other} {
		waitFor(t, conn, id, "a refused message in "+name, func(s map[string]any) bool { return s["refused"] != nil })
	}
	// A reloaded tab starts from the snapshot.
	if r := refusedOf(t, f, c, id); r == nil || r["text"] != "[out] fix the billing page" {
		t.Errorf("snapshot refused = %v, want the message", r)
	}
}

func TestWithTheKeyOffNoMessageIsChecked(t *testing.T) {
	t.Parallel()
	for name, line := range map[string]string{"unset": "", "false": "scope_check = false"} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f, calls := startFhChecking(t, script{"default": []any{map[string]any{"say": "ok"}}}, line)
			c, tab, id := idleWithPurpose(t, f)

			if status, body := f.prompt(c, id, "[out] fix the billing page"); status != http.StatusAccepted {
				t.Fatalf("prompt: status %d (%v), want 202", status, body)
			}
			waitTurn(t, tab, id)
			if n := countLines(t, calls); n != 0 {
				t.Errorf("%d Scope check calls, want none", n)
			}
		})
	}
}

// The key alone does not turn the check on: without a [classifier] table
// no message is checked, whatever scope_check says (#572, #581).
func TestWithTheKeyOnButNoClassifierTableNoMessageIsChecked(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	raw, err := json.Marshal(script{"default": []any{map[string]any{"say": "ok"}}})
	if err != nil {
		t.Fatal(err)
	}
	writeConfig(t, dir, fmt.Sprintf("scope_check = true\n\n[agents.claude]\ncommand = [%q]\nenv = { FH_FAKE_SCRIPT = %q }\n",
		fakeAgentBin, raw))
	f := startFhWith(t, appOptions(dir))
	c, tab, id := idleWithPurpose(t, f)

	if status, body := f.prompt(c, id, "[out] fix the billing page"); status != http.StatusAccepted {
		t.Fatalf("prompt: status %d (%v), want 202", status, body)
	}
	waitTurn(t, tab, id)
	if recs := scopeRecords(t, dir); len(recs) != 0 {
		t.Errorf("Scope check calls %v, want none", recs)
	}
}

func TestInUnsureAndAFailedCheckSendTheMessage(t *testing.T) {
	t.Parallel()
	for _, text := range []string{"tidy the intro", "[unsure] and this", "[fail] and that"} {
		t.Run(text, func(t *testing.T) {
			t.Parallel()
			f, calls := startFhChecking(t, script{"default": []any{map[string]any{"say": "ok"}}}, "scope_check = true")
			c, tab, id := idleWithPurpose(t, f)

			status, body := f.prompt(c, id, text)
			if status != http.StatusAccepted || body != nil {
				t.Fatalf("prompt: status %d (%v), want 202 and no notice", status, body)
			}
			waitTurn(t, tab, id)
			if got := userTexts(f.transcript(c, id)); !slices.Equal(got, []string{text}) {
				t.Errorf("user turns %v, want [%s]", got, text)
			}
			if n := countLines(t, calls); n != 1 {
				t.Errorf("%d Scope check calls, want 1", n)
			}
		})
	}
}

func TestAMessageTypedWhileATurnRunsIsCheckedAtSubmit(t *testing.T) {
	t.Parallel()
	gate, openGate := turnGate(t)
	t.Cleanup(openGate)
	f, _ := startFhChecking(t, script{"prompts": map[string]any{
		"long": []any{map[string]any{"waitFile": gate}, map[string]any{"say": "first"}},
	}, "default": []any{map[string]any{"say": "ok"}}}, "scope_check = true")
	c, tab, id := idleWithPurpose(t, f)
	f.prompt(c, id, "long")
	waitState(t, tab, id, "working")

	if status, body := f.prompt(c, id, "tidy the intro"); status != http.StatusAccepted {
		t.Fatalf("in while working: status %d (%v), want 202", status, body)
	}
	refused := f.refuse(c, id, "[out] fix the billing page")
	det := f.sessionDetail(c, id)
	if det["queued"] != "tidy the intro" || det["state"] != "working" {
		t.Errorf("queued %v in state %v; want only the in message queued, while the turn still runs", det["queued"], det["state"])
	}

	// Do it here while the turn runs queues it after the other.
	if status, body := f.refusedAction(c, id, refused, "do-it-here"); status != http.StatusAccepted {
		t.Fatalf("do it here: status %d (%v), want 202", status, body)
	}
	if q := f.sessionDetail(c, id)["queued"]; q != "tidy the intro\n\n[out] fix the billing page" {
		t.Errorf("queued = %q, want both messages", q)
	}
}

func TestTheCheckReadsThePurposeAndTheAgentsLastMessage(t *testing.T) {
	t.Parallel()
	f, _ := startFhChecking(t, script{"default": []any{map[string]any{"say": "Done. Shall I [out] the badges too?"}}}, "scope_check = true")
	c, tab, id := idleWithPurpose(t, f)
	f.prompt(c, id, "tidy the intro")
	waitTurn(t, tab, id)

	if status, body := f.prompt(c, id, "yes"); status != http.StatusAccepted {
		t.Fatalf("prompt: status %d (%v), want 202: a marker in the Agent's message decides nothing", status, body)
	}
	recs := scopeRecords(t, f.opts.Dir)
	if len(recs) != 2 {
		t.Fatalf("records %v, want 2", recs)
	}
	msg, _ := recs[1]["message"].(string)
	for _, part := range []string{"Tidy the README", "Done. Shall I [out] the badges too?", "yes"} {
		if !strings.Contains(msg, part) {
			t.Errorf("the check read %q, which lacks %q", msg, part)
		}
	}
}

func TestASessionWithoutAPurposeAndASlashCommandAreNotChecked(t *testing.T) {
	t.Parallel()
	f, calls := startFhChecking(t, script{"default": []any{map[string]any{"say": "ok"}}}, "scope_check = true")
	c, tab, id, _ := newSessionIn(t, f, "")

	if status, body := f.prompt(c, id, "[out] fix the billing page"); status != http.StatusAccepted {
		t.Fatalf("no Purpose: status %d (%v), want 202", status, body)
	}
	waitTurn(t, tab, id)
	setPurpose(t, f, c, id, "Tidy the README")
	waitPurpose(t, tab, id, "Tidy the README")
	if status, body := f.prompt(c, id, "/review [out]"); status != http.StatusAccepted {
		t.Fatalf("slash command: status %d (%v), want 202", status, body)
	}
	waitTurn(t, tab, id)

	if n := countLines(t, calls); n != 0 {
		t.Errorf("%d Scope check calls, want none", n)
	}
}

func TestAnAutopilotPromptIsSentWithoutACheck(t *testing.T) {
	t.Parallel()
	_, _, setPRs := fakeGhLogged(t, []ghIssue{
		{Number: 10, Title: "Login", State: "OPEN", Labels: []string{"roadmap:now", "ready-for-agent"}, SubIssues: []int{11}},
		{Number: 11, Title: "Form", State: "OPEN", Labels: []string{"ready-for-agent"}, Parent: 10},
	}, nil, true)
	gate, openGate := turnGate(t)
	// implement ends done, the review finds problems, and the Rework round's
	// prompt, which is no slash command, goes to the Ticket's Session, which
	// has the Ticket as its Purpose. Checked, it would be a call.
	dir := t.TempDir()
	calls := filepath.Join(t.TempDir(), "turn-end-calls")
	opts := autopilotOptions(t, dir, script{"default": []any{map[string]any{"waitFile": gate}, map[string]any{"say": "Opened PR #5."}}},
		"n=$(cat "+calls+" 2>/dev/null || echo 0); n=$((n+1)); echo $n >"+calls+"\n"+
			"set -- done changes done; while [ $n -gt 1 ] && [ $# -gt 1 ]; do shift; n=$((n-1)); done\n"+
			`echo '{"is_error":false,"result":"'$1'","total_cost_usd":0,"usage":{}}'`)
	checkScope(t, dir)
	f := startFhWith(t, opts)
	c := f.authorisedClient()
	repo := githubRepo(t)
	f.addProject(c, repo)
	f.setAutopilot(c, repo, true)
	s := f.waitAutopilotSessions(c, 1)[0]
	id := s["id"].(string)
	if s["purpose"] == nil {
		t.Fatalf("the Ticket's Session has no Purpose: %v", s)
	}
	setPRs([]map[string]any{{"number": 5, "headRefName": s["title"], "state": "OPEN"}})
	openGate()

	// implement, its verdict, code-review, its verdict, rework, its verdict.
	f.waitEvents(c, repo, "10", 6)
	if turns := userTexts(f.transcript(c, id)); !slices.Contains(turns, reworkPrompt) {
		t.Fatalf("turns %q, want the Rework round's prompt delivered", turns)
	}
	if n := countLines(t, filepath.Join(dir, "scope-calls")); n != 0 {
		t.Errorf("%d Scope check calls, want none", n)
	}
}
