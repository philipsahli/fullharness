package classify_test

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/philipsahli/fullharness/internal/classify"
)

// fakeProvider answers every message with text, or fails with err.
type fakeProvider struct {
	name string
	text string
	err  error
	// answers, when set, maps a message to its answer.
	answers map[string]string
	calls   int
	last    string // the last message it read
	// lastInstruction and lastDeadline are what the last call came with.
	lastInstruction string
	lastDeadline    time.Time
}

func (p *fakeProvider) Name() string { return p.name }

func (p *fakeProvider) Classify(ctx context.Context, instruction, message string) (classify.Answer, error) {
	p.calls++
	p.last = message
	p.lastInstruction = instruction
	p.lastDeadline, _ = ctx.Deadline()
	if p.err != nil {
		return classify.Answer{}, p.err
	}
	text := p.text
	if a, ok := p.answers[message]; ok {
		text = a
	}
	return classify.Answer{Text: text, InputTokens: 120, OutputTokens: 1, CostUSD: 0.0001}, nil
}

func newClassifier(t *testing.T, p classify.Provider) (*classify.Classifier, string) {
	t.Helper()
	dir := t.TempDir()
	c, err := classify.New(p, dir, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	return c, dir
}

func turn(message string) classify.Input {
	return classify.Input{Session: "s1", StopReason: "end_turn", Message: message}
}

func TestTheProviderClassifiesAnUnclearTurnEnd(t *testing.T) {
	for answer, want := range map[string]classify.Verdict{
		"asking":    classify.Asking,
		"done":      classify.Done,
		"stuck":     classify.Stuck,
		"changes":   classify.Changes,
		" Done.\n":  classify.Done,
		"ASKING":    classify.Asking,
		"maybe":     classify.Unsure,
		"done, but": classify.Unsure,
		"":          classify.Unsure,
	} {
		c, _ := newClassifier(t, &fakeProvider{name: "fake", text: answer})
		r := c.Classify(context.Background(), turn("I changed the form."))
		if r.Verdict != want {
			t.Errorf("answer %q: verdict %q, want %q", answer, r.Verdict, want)
		}
		if r.StopPoint() != (want != classify.Done) {
			t.Errorf("answer %q: StopPoint %v; only done goes on without the user", answer, r.StopPoint())
		}
	}
}

func TestAProviderErrorIsAStopPoint(t *testing.T) {
	c, _ := newClassifier(t, &fakeProvider{name: "fake", err: errors.New("claude: not logged in")})
	r := c.Classify(context.Background(), turn("I changed the form."))
	if r.Verdict != classify.Unsure || !r.StopPoint() {
		t.Errorf("verdict %q, StopPoint %v; want unsure and a Stop point", r.Verdict, r.StopPoint())
	}
	s, err := c.Stats()
	if err != nil {
		t.Fatal(err)
	}
	if s.Calls != 1 || s.Errors != 1 {
		t.Errorf("stats %+v, want 1 call that failed", s)
	}
}

func TestRulesDecideWithoutTheProvider(t *testing.T) {
	cases := []struct {
		name string
		in   classify.Input
		want classify.Verdict
	}{
		{"open permission request", classify.Input{StopReason: "end_turn", Message: "Done.", PendingPermission: true}, classify.Asking},
		{"the Agent refused the turn", classify.Input{Err: "rate limited"}, classify.Stuck},
		{"refusal", classify.Input{StopReason: "refusal", Message: "I can't help."}, classify.Stuck},
		{"max_tokens", classify.Input{StopReason: "max_tokens", Message: "and then"}, classify.Stuck},
		{"cancelled by the user", classify.Input{StopReason: "cancelled"}, classify.Asking},
		{"no message to read", classify.Input{StopReason: "end_turn", Message: "  "}, classify.Unsure},
	}
	for _, tc := range cases {
		p := &fakeProvider{name: "fake", text: "done"}
		c, _ := newClassifier(t, p)
		r := c.Classify(context.Background(), tc.in)
		if r.Verdict != tc.want {
			t.Errorf("%s: verdict %q, want %q", tc.name, r.Verdict, tc.want)
		}
		if !strings.HasPrefix(r.By, "rule:") {
			t.Errorf("%s: decided by %q, want a rule", tc.name, r.By)
		}
		if p.calls != 0 {
			t.Errorf("%s: the provider was called %d times, want 0", tc.name, p.calls)
		}
	}
}

func TestEachCallIsMeasured(t *testing.T) {
	c, _ := newClassifier(t, &fakeProvider{name: "fake", text: "done"})
	c.Classify(context.Background(), turn("one"))
	c.Classify(context.Background(), turn("two"))

	s, err := c.Stats()
	if err != nil {
		t.Fatal(err)
	}
	if s.Calls != 2 || s.InputTokens != 240 || s.OutputTokens != 2 {
		t.Errorf("stats %+v, want 2 calls, 240 input and 2 output tokens", s)
	}
	if s.CostUSD < 0.00019 || s.CostUSD > 0.00021 {
		t.Errorf("cost %v, want 0.0002", s.CostUSD)
	}
	if s.MeanLatencyMS <= 0 {
		t.Errorf("mean latency %vms, want it measured", s.MeanLatencyMS)
	}
}

func TestAnOverrideIsCountedAgainstTheVerdict(t *testing.T) {
	c, _ := newClassifier(t, &fakeProvider{name: "fake", text: "done"})
	wrong := c.Classify(context.Background(), turn("Should I open the PR?"))
	right := c.Classify(context.Background(), turn("All done."))

	if err := c.Override(wrong.ID, classify.Asking); err != nil {
		t.Fatal(err)
	}
	// Confirming the verdict is no override.
	if err := c.Override(right.ID, classify.Done); err != nil {
		t.Fatal(err)
	}
	s, err := c.Stats()
	if err != nil {
		t.Fatal(err)
	}
	if s.Calls != 2 || s.Overrides != 1 {
		t.Errorf("stats %+v, want 2 calls and 1 override", s)
	}
	if err := c.Override("no-such-call", classify.Done); !errors.Is(err, classify.ErrNoCall) {
		t.Errorf("override of an unknown call: %v, want ErrNoCall", err)
	}
	if err := c.Override(right.ID, classify.Unsure); !errors.Is(err, classify.ErrVerdict) {
		t.Errorf("override to unsure: %v, want ErrVerdict", err)
	}
}

func TestTheReplaySetRunsAgainstAnotherProvider(t *testing.T) {
	c, dir := newClassifier(t, &fakeProvider{name: "first", text: "done"})
	asked := c.Classify(context.Background(), turn("Should I open the PR?"))
	c.Classify(context.Background(), turn("All done."))
	if err := c.Override(asked.ID, classify.Asking); err != nil {
		t.Fatal(err)
	}

	// The replay set is on disk: a new Classifier over the same folder
	// reads it.
	again, err := classify.New(&fakeProvider{name: "first"}, dir, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	other := &fakeProvider{name: "other", answers: map[string]string{
		"Should I open the PR?": "asking",
		"All done.":             "stuck",
	}}
	rep, err := again.Replay(context.Background(), other)
	if err != nil {
		t.Fatal(err)
	}
	if len(rep.Cases) != 2 || rep.Agree != 1 {
		t.Fatalf("replay %+v, want 2 cases and 1 agreement", rep)
	}
	for _, rc := range rep.Cases {
		want := map[string]classify.Verdict{"Should I open the PR?": classify.Asking, "All done.": classify.Done}[rc.Message]
		if rc.Want != want {
			t.Errorf("case %q: want %q, expected %q (the override wins over the verdict)", rc.Message, rc.Want, want)
		}
	}
	// A replay measures the other provider; it adds nothing to the set.
	s, err := again.Stats()
	if err != nil {
		t.Fatal(err)
	}
	if s.Calls != 2 {
		t.Errorf("calls %d after a replay, want 2", s.Calls)
	}
}

func TestTheCommandProviderReadsClaudeJSON(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the fake command is a shell script")
	}
	dir := t.TempDir()
	script := filepath.Join(dir, "fakeclaude")
	// Prints what `claude -p --output-format json` prints, and fails the way
	// it does when it can't log in.
	body := `#!/bin/sh
msg=$(cat)
case "$msg" in
  *login*) echo '{"type":"result","is_error":true,"result":"Invalid API key","duration_ms":10,"total_cost_usd":0,"usage":{"input_tokens":0,"output_tokens":0}}'; exit 1 ;;
  *) echo '{"type":"result","is_error":false,"result":"asking","duration_ms":800,"total_cost_usd":0.00012,"usage":{"input_tokens":150,"output_tokens":2}}' ;;
esac
`
	if err := os.WriteFile(script, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	p := classify.NewCommand("fake claude", []string{script})

	a, err := p.Classify(context.Background(), classify.Instruction, "Should I open the PR?")
	if err != nil {
		t.Fatal(err)
	}
	if a.Text != "asking" || a.InputTokens != 150 || a.OutputTokens != 2 || a.CostUSD != 0.00012 {
		t.Errorf("answer %+v", a)
	}
	if _, err := p.Classify(context.Background(), classify.Instruction, "needs a login"); err == nil || !strings.Contains(err.Error(), "Invalid API key") {
		t.Errorf("error %v, want the CLI's message", err)
	}
}

func TestTheDefaultProviderRunsClaudeOnTheUsersLogin(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the fake claude is a shell script")
	}
	bin := t.TempDir()
	// Answers "stuck" when it gets an API key, which would bill the key
	// instead of using the user's Claude login, and records its arguments.
	body := `#!/bin/sh
cat >/dev/null
printf '%s\n' "$@" > "$(dirname "$0")/args"
if [ -n "$ANTHROPIC_API_KEY" ]; then answer=stuck; else answer=done; fi
echo "{\"is_error\":false,\"result\":\"$answer\",\"usage\":{}}"
`
	if err := os.WriteFile(filepath.Join(bin, "claude"), []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("ANTHROPIC_API_KEY", "your-api-key")

	a, err := classify.NewClaude().Classify(context.Background(), classify.Instruction, "All done.")
	if err != nil {
		t.Fatal(err)
	}
	if a.Text != "done" {
		t.Errorf("answer %q: claude got ANTHROPIC_API_KEY", a.Text)
	}
	args, err := os.ReadFile(filepath.Join(bin, "args"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(args), "claude-haiku-5-5") || !strings.Contains(string(args), "-p\n") {
		t.Errorf("claude ran with %q, want -p and Haiku", args)
	}
	if !strings.Contains(string(args), "--system-prompt\n"+classify.Instruction) {
		t.Errorf("claude ran with %q, want the instruction as its system prompt", args)
	}
}

func TestALongMessageIsCutToItsEnd(t *testing.T) {
	p := &fakeProvider{name: "fake", text: "asking"}
	c, _ := newClassifier(t, p)
	long := strings.Repeat("ä", classify.MaxMessage) + " Should I open the PR?"
	c.Classify(context.Background(), turn(long))

	if len(p.last) > classify.MaxMessage || !strings.HasSuffix(p.last, "Should I open the PR?") {
		t.Errorf("the provider read %d bytes ending %q, want at most %d ending with the question",
			len(p.last), p.last[max(0, len(p.last)-30):], classify.MaxMessage)
	}
	if !utf8.ValidString(p.last) {
		t.Error("the cut split a character")
	}
}

func TestResolvingAStopPointIsNoOverride(t *testing.T) {
	failing := &fakeProvider{name: "fake", err: errors.New("claude: not logged in")}
	c, _ := newClassifier(t, failing)
	unsure := c.Classify(context.Background(), turn("Should I open the PR?"))
	if err := c.Override(unsure.ID, classify.Asking); err != nil {
		t.Fatal(err)
	}
	s, err := c.Stats()
	if err != nil {
		t.Fatal(err)
	}
	// The classifier didn't claim anything, so deciding it isn't a mistake
	// it made; it is a Stop point the user resolved.
	if s.Overrides != 0 || s.Resolved != 1 {
		t.Errorf("stats %+v, want 0 overrides and 1 resolved", s)
	}
}

func TestAHungCommandEndsWithItsContext(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the fake command is a shell script")
	}
	dir := t.TempDir()
	script := filepath.Join(dir, "hangs")
	// A child that keeps stdout open, as an MCP server started by claude
	// might, and a parent that never answers.
	body := "#!/bin/sh\nsleep 30 &\nsleep 30\n"
	if err := os.WriteFile(script, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
	defer cancel()
	start := time.Now()
	_, err := classify.NewCommand("hangs", []string{script}).Classify(ctx, classify.Instruction, "All done.")
	if err == nil {
		t.Fatal("a hung command answered")
	}
	if d := time.Since(start); d > 5*time.Second {
		t.Errorf("Classify returned after %v; the child holding stdout kept it waiting", d)
	}
}

func TestAnyClaudeCommandRunsOnTheUsersLogin(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the fake claude is a shell script")
	}
	bin := t.TempDir()
	body := `#!/bin/sh
cat >/dev/null
if [ -n "$ANTHROPIC_API_KEY" ]; then answer=stuck; else answer=done; fi
echo "{\"is_error\":false,\"result\":\"$answer\",\"usage\":{}}"
`
	if err := os.WriteFile(filepath.Join(bin, "claude"), []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("ANTHROPIC_API_KEY", "your-api-key")

	// A [classifier] command with another model still runs claude.
	p := classify.NewCommand("claude sonnet", []string{filepath.Join(bin, "claude"), "-p", "--model", "claude-sonnet-5-5"})
	a, err := p.Classify(context.Background(), classify.Instruction, "All done.")
	if err != nil {
		t.Fatal(err)
	}
	if a.Text != "done" {
		t.Errorf("answer %q: a configured claude got ANTHROPIC_API_KEY", a.Text)
	}
}

func TestACommandThatAnsweredIsNotFailedByAChildHoldingItsOutput(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the fake command is a shell script")
	}
	dir := t.TempDir()
	script := filepath.Join(dir, "answers")
	// A child that keeps stdout and stderr open after the command answered
	// and exited, as an MCP server started by claude might (#266).
	body := "#!/bin/sh\ncat >/dev/null\nsleep 4 &\n" +
		`echo '{"is_error":false,"result":"done","usage":{}}'` + "\n"
	if err := os.WriteFile(script, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	a, err := classify.NewCommand("answers", []string{script}).Classify(context.Background(), classify.Instruction, "All done.")
	if err != nil {
		t.Fatalf("a command that exited cleanly failed: %v", err)
	}
	if a.Text != "done" {
		t.Errorf("answer %q, want done", a.Text)
	}
}

// fits is a second kind of call, as a later caller would define it.
var fits = classify.Kind{
	Name:        "fits",
	Instruction: "Does the message fit the topic? Answer with exactly one word: in or out.",
	Verdicts:    []classify.Verdict{"in", "out"},
	Timeout:     5 * time.Second,
}

// records reads the calls in dir's record file, as the file holds them.
func records(t *testing.T, dir string) []map[string]any {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(dir, "classifier.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	var out []map[string]any
	for _, ln := range strings.Split(strings.TrimSpace(string(data)), "\n") {
		var rec struct {
			Call map[string]any `json:"call"`
		}
		if err := json.Unmarshal([]byte(ln), &rec); err != nil {
			t.Fatalf("record %q: %v", ln, err)
		}
		if rec.Call != nil {
			out = append(out, rec.Call)
		}
	}
	return out
}

func TestASecondKindRunsOnTheClassifierCommand(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the fake command is a shell script")
	}
	script := filepath.Join(t.TempDir(), "fakeclaude")
	// Answers by the instruction it was given, which is its last argument: a
	// turn-end word for the turn-end instruction, "out" for the other kind.
	body := `#!/bin/sh
cat >/dev/null
for a in "$@"; do instruction=$a; done
case "$instruction" in
  *"in or out"*) answer=out ;;
  *) answer=done ;;
esac
echo "{\"is_error\":false,\"result\":\"$answer\",\"total_cost_usd\":0.0001,\"usage\":{\"input_tokens\":90,\"output_tokens\":1}}"
`
	if err := os.WriteFile(script, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	c, dir := newClassifier(t, classify.NewCommand("fake claude", []string{script}))

	r, err := c.Ask(context.Background(), fits, "s1", "Also rename the config file.")
	if err != nil {
		t.Fatal(err)
	}
	if r.Verdict != "out" || r.By != "fake claude" || r.ID == "" {
		t.Errorf("result %+v, want out by the fake claude, with the record's ID", r)
	}
	if turnEnd := c.Classify(context.Background(), turn("All done.")); turnEnd.Verdict != classify.Done {
		t.Errorf("turn-end verdict %q on the same command, want done", turnEnd.Verdict)
	}

	kinds := map[string]string{} // verdict by kind
	for _, rec := range records(t, dir) {
		kinds[rec["kind"].(string)] = rec["verdict"].(string)
	}
	if len(kinds) != 2 || kinds["fits"] != "out" || kinds["turn-end"] != "done" {
		t.Errorf("recorded verdicts by kind %v, want fits: out and turn-end: done", kinds)
	}
	s, err := c.StatsOf(fits)
	if err != nil {
		t.Fatal(err)
	}
	if s.Calls != 1 || s.InputTokens != 90 || s.MeanLatencyMS <= 0 {
		t.Errorf("stats of the second kind %+v, want its 1 call, measured", s)
	}
}

func TestAnAnswerOutsideTheKindsVerdictsIsAnError(t *testing.T) {
	// "done" is a turn-end verdict, but not one of this kind's.
	for _, answer := range []string{"done", "maybe", ""} {
		p := &fakeProvider{name: "fake", text: answer}
		c, _ := newClassifier(t, p)
		r, err := c.Ask(context.Background(), fits, "s1", "Also rename the config file.")
		if !errors.Is(err, classify.ErrAnswer) {
			t.Errorf("answer %q: error %v, want ErrAnswer", answer, err)
		}
		if r.Verdict != classify.Unsure {
			t.Errorf("answer %q: verdict %q, want unsure", answer, r.Verdict)
		}
		if p.lastInstruction != fits.Instruction {
			t.Errorf("the provider got the instruction %q, want the kind's", p.lastInstruction)
		}
	}
	// And the other way round: the turn-end call takes no "in".
	c, _ := newClassifier(t, &fakeProvider{name: "fake", text: "in"})
	if r := c.Classify(context.Background(), turn("I changed the form.")); r.Verdict != classify.Unsure {
		t.Errorf("turn-end verdict %q for the answer \"in\", want unsure", r.Verdict)
	}
}

func TestAFailedCallOfAKindIsAnError(t *testing.T) {
	failure := errors.New("claude: not logged in")
	c, _ := newClassifier(t, &fakeProvider{name: "fake", err: failure})
	r, err := c.Ask(context.Background(), fits, "s1", "Also rename the config file.")
	if !errors.Is(err, failure) || r.Verdict != classify.Unsure {
		t.Errorf("verdict %q, error %v; want unsure and the provider's error", r.Verdict, err)
	}
	s, err := c.StatsOf(fits)
	if err != nil {
		t.Fatal(err)
	}
	if s.Calls != 1 || s.Errors != 1 {
		t.Errorf("stats %+v, want 1 call that failed", s)
	}
}

func TestACallerSetsItsOwnTimeout(t *testing.T) {
	p := &fakeProvider{name: "fake", text: "in"}
	c, _ := newClassifier(t, p)
	before := time.Now()
	if _, err := c.Ask(context.Background(), fits, "s1", "Fix the typo."); err != nil {
		t.Fatal(err)
	}
	if left := p.lastDeadline.Sub(before); left <= 0 || left > fits.Timeout+time.Second {
		t.Errorf("the call had %v to answer, want the kind's %v", left, fits.Timeout)
	}
	// The turn-end call keeps its own, longer one.
	before = time.Now()
	c.Classify(context.Background(), turn("All done."))
	if left := p.lastDeadline.Sub(before); left <= fits.Timeout+time.Second || left > classify.Timeout+time.Second {
		t.Errorf("the turn-end call had %v to answer, want %v", left, classify.Timeout)
	}
}

func TestTheTotalsCountTurnEndCallsOnly(t *testing.T) {
	p := &fakeProvider{name: "fake", answers: map[string]string{"All done.": "done", "Fix the typo.": "in"}}
	c, _ := newClassifier(t, p)
	c.Classify(context.Background(), turn("All done."))
	var other classify.Result
	for range 3 {
		var err error
		if other, err = c.Ask(context.Background(), fits, "s1", "Fix the typo."); err != nil {
			t.Fatal(err)
		}
	}
	// An override is a turn-end verdict; a call of another kind takes none.
	if err := c.Override(other.ID, classify.Asking); !errors.Is(err, classify.ErrNoCall) {
		t.Errorf("override of a call of another kind: %v, want ErrNoCall", err)
	}
	s, err := c.Stats()
	if err != nil {
		t.Fatal(err)
	}
	if s.Calls != 1 || s.InputTokens != 120 || s.Unsure != 0 {
		t.Errorf("totals %+v, want the 1 turn-end call with its 120 input tokens", s)
	}
	// A replay asks the turn-end question, so it takes turn-end records only.
	rep, err := c.Replay(context.Background(), &fakeProvider{name: "other", text: "done"})
	if err != nil {
		t.Fatal(err)
	}
	if len(rep.Cases) != 1 || rep.Cases[0].Message != "All done." {
		t.Errorf("replay cases %+v, want the 1 turn-end record", rep.Cases)
	}
}

// fitsWhy is fits with a reason before the verdict (#630).
var fitsWhy = classify.Kind{
	Name:        "fits-why",
	Instruction: "Does the message fit the topic? Say why, then a dash and in or out.",
	Verdicts:    []classify.Verdict{"in", "out"},
	Reason:      true,
}

func TestAKindWithAReasonReadsTheReasonThenTheVerdict(t *testing.T) {
	cases := []struct {
		answer string
		want   classify.Verdict
		reason string
	}{
		{"asks about the billing page - out", "out", "asks about the billing page"},
		{"a fix of the form: In", "in", "a fix of the form"},
		{"the same Ticket — in.", "in", "the same Ticket"},
		{"Another topic,\nnot the form - OUT", "out", "Another topic, not the form"},
		{" in\n", "in", ""},
		// The verdict is the last word: a reason that ends in a verdict word
		// after the verdict does not count, nor does the old verdict-first
		// format.
		{"out - asks about the billing page", classify.Unsure, ""},
		{"OUT. Another topic\nand a second line", classify.Unsure, ""},
		{"inside the scope", classify.Unsure, ""},
		{"can't tell - maybe", classify.Unsure, ""},
		{"stand-in", classify.Unsure, ""},
		// Any Unicode space, or none, between the separator and the verdict.
		{"the same Ticket —in", "in", "the same Ticket"},
		{"another topic - out", "out", "another topic"},
		{"another topic -　out", "out", "another topic"},
		{"another topic -out", "out", "another topic"},
		// Markdown or brackets around the verdict.
		{"**out**", "out", ""},
		{"`in`", "in", ""},
		{"(out)", "out", ""},
		{"another topic - **out**.", "out", "another topic"},
		{"a billing export\n\n**out**", "out", "a billing export"},
		// A note after the verdict's line is not part of the answer; two
		// lines that end in different verdicts are no answer.
		{"another topic - out\nNote: the scope names only the form.", "out", "another topic"},
		{"the form - in\nthe billing page - out", classify.Unsure, ""},
		// The verdict follows a separator or stands alone on its line: a
		// reason that happens to end in a verdict word is no answer.
		{"the user wants to check it out", classify.Unsure, ""},
		{"it is a fix of the form and in", classify.Unsure, ""},
	}
	for _, tc := range cases {
		c, _ := newClassifier(t, &fakeProvider{name: "fake", text: tc.answer})
		r, err := c.Ask(context.Background(), fitsWhy, "s1", "Fix the typo.")
		if r.Verdict != tc.want || r.Reason != tc.reason {
			t.Errorf("answer %q: verdict %q, reason %q; want %q, %q", tc.answer, r.Verdict, r.Reason, tc.want, tc.reason)
		}
		if (tc.want == classify.Unsure) != errors.Is(err, classify.ErrAnswer) {
			t.Errorf("answer %q: error %v", tc.answer, err)
		}
		// The error carries the raw answer, so a failed call can be
		// diagnosed from it.
		if err != nil && !strings.Contains(err.Error(), strconv.Quote(tc.answer)) {
			t.Errorf("answer %q: error %q lacks the raw answer", tc.answer, err)
		}
	}
	// A kind that takes unsure as an answer: a garbled answer is still
	// ErrAnswer, an unsure one is not.
	maybe := classify.Kind{Name: "maybe", Verdicts: []classify.Verdict{"in", "out", classify.Unsure}, Reason: true}
	for answer, wantErr := range map[string]bool{"can't tell - unsure": false, "perhaps": true} {
		c, _ := newClassifier(t, &fakeProvider{name: "fake", text: answer})
		r, err := c.Ask(context.Background(), maybe, "s1", "Fix the typo.")
		if r.Verdict != classify.Unsure || errors.Is(err, classify.ErrAnswer) != wantErr {
			t.Errorf("answer %q: verdict %q, error %v; want unsure, ErrAnswer %v", answer, r.Verdict, err, wantErr)
		}
	}
	// A kind without a reason still takes one word only.
	c, _ := newClassifier(t, &fakeProvider{name: "fake", text: "another topic - out"})
	if r, _ := c.Ask(context.Background(), fits, "s1", "Fix the typo."); r.Verdict != classify.Unsure {
		t.Errorf("verdict %q for a reason the kind takes none of, want unsure", r.Verdict)
	}
}

func TestARecordWithoutAKindIsATurnEndRecord(t *testing.T) {
	dir := t.TempDir()
	// A line as fh wrote it before records named their kind.
	old := `{"kind":"call","call":{"id":"a1","time":"2026-11-02T10:00:00Z","session":"s1","provider":"fake","message":"All done.","answer":"done","verdict":"done","latencyMs":900,"inputTokens":150,"outputTokens":1,"costUsd":0.0001}}` + "\n"
	if err := os.WriteFile(filepath.Join(dir, "classifier.jsonl"), []byte(old), 0o600); err != nil {
		t.Fatal(err)
	}
	c, err := classify.New(&fakeProvider{name: "fake"}, dir, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	s, err := c.Stats()
	if err != nil {
		t.Fatal(err)
	}
	if s.Calls != 1 || s.MeanLatencyMS != 900 || s.InputTokens != 150 {
		t.Errorf("totals %+v, want the old record counted as a turn-end call", s)
	}
	other, err := c.StatsOf(fits)
	if err != nil {
		t.Fatal(err)
	}
	if other.Calls != 0 {
		t.Errorf("stats of another kind %+v, want no calls", other)
	}
}

// line is a kind without verdicts: it asks for a line of text (#573).
var line = classify.Kind{Name: "line", Instruction: "Say in one line what the message asks for."}

func TestAKindWithoutVerdictsTakesTheAnswerAsText(t *testing.T) {
	c, dir := newClassifier(t, &fakeProvider{name: "fake", text: "  Tidy the README\n"})

	r, err := c.Ask(context.Background(), line, "s1", "please tidy the readme")
	if err != nil {
		t.Fatal(err)
	}
	if r.Text != "Tidy the README" || r.By != "fake" || r.ID == "" {
		t.Errorf("result %+v, want the text without surrounding space, by fake, with the record's ID", r)
	}
	recs := records(t, dir)
	if len(recs) != 1 || recs[0]["kind"] != "line" || recs[0]["answer"] != "  Tidy the README\n" {
		t.Errorf("records %v, want the 1 call under its kind with the answer as given", recs)
	}
	s, err := c.StatsOf(line)
	if err != nil {
		t.Fatal(err)
	}
	if s.Calls != 1 || s.Unsure != 0 || s.CostUSD != 0.0001 || s.MeanLatencyMS <= 0 {
		t.Errorf("stats %+v, want 1 measured call that is not unsure", s)
	}
}

func TestAnEmptyAnswerToAKindWithoutVerdictsIsAnError(t *testing.T) {
	c, _ := newClassifier(t, &fakeProvider{name: "fake", text: " \n"})

	r, err := c.Ask(context.Background(), line, "s1", "please tidy the readme")
	if !errors.Is(err, classify.ErrAnswer) || r.Verdict != classify.Unsure || r.Text != "" {
		t.Errorf("result %+v, error %v; want unsure with no text and ErrAnswer", r, err)
	}
}

func TestAButtonIsRecordedAgainstAnyKindsCallButNoUnknownOne(t *testing.T) {
	c, dir := newClassifier(t, &fakeProvider{name: "fake", text: "out"})
	r, err := c.Ask(context.Background(), fits, "s1", "Also rename the config file.")
	if err != nil {
		t.Fatal(err)
	}

	if err := c.Button(r.ID, "dismiss"); err != nil {
		t.Fatalf("button on the call: %v", err)
	}
	if err := c.Button("nosuch", "dismiss"); !errors.Is(err, classify.ErrNoCall) {
		t.Errorf("button on no call: %v, want ErrNoCall", err)
	}
	// The call's record stays as written; the button is a line after it.
	data, err := os.ReadFile(filepath.Join(dir, "classifier.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(string(data)), "\n")
	var last struct{ Kind, Of, Button string }
	if err := json.Unmarshal([]byte(lines[len(lines)-1]), &last); err != nil {
		t.Fatal(err)
	}
	if len(lines) != 2 || last.Kind != "button" || last.Of != r.ID || last.Button != "dismiss" {
		t.Errorf("record file %q, want the call and one button line for it", lines)
	}
}
