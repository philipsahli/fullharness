package scopecheck_test

import (
	"context"
	"errors"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/philipsahli/fullharness/internal/classify"
	"github.com/philipsahli/fullharness/internal/scopecheck"
)

// fakeProvider stands in for the [classifier] command: it answers every
// call with text, or fails with err, and keeps what it was asked.
type fakeProvider struct {
	text string
	err  error
	// block makes it wait until its call's context ends, as a hung command
	// does.
	block bool

	calls           int
	lastInstruction string
	lastMessage     string
	lastDeadline    time.Time
}

func (p *fakeProvider) Name() string { return "fake" }

func (p *fakeProvider) Classify(ctx context.Context, instruction, message string) (classify.Answer, error) {
	p.calls++
	p.lastInstruction, p.lastMessage = instruction, message
	p.lastDeadline, _ = ctx.Deadline()
	if p.block {
		<-ctx.Done()
		return classify.Answer{}, ctx.Err()
	}
	if p.err != nil {
		return classify.Answer{}, p.err
	}
	return classify.Answer{Text: p.text, InputTokens: 300, OutputTokens: 12, CostUSD: 0.0003}, nil
}

func newChecker(t *testing.T, p *fakeProvider) (*scopecheck.Checker, *classify.Classifier) {
	t.Helper()
	c, err := classify.New(p, t.TempDir(), slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	return scopecheck.New(c), c
}

func message(text string) scopecheck.Input {
	return scopecheck.Input{
		Session: "s1",
		Scope:   "Ticket #12: Add a dark mode to the settings page",
		Message: text,
	}
}

func TestASlashCommandIsInWithoutACall(t *testing.T) {
	for _, text := range []string{"/code-review", "  /compact keep the plan", "/mattpocock-skills:tdd"} {
		p := &fakeProvider{text: "out - another topic"}
		ch, _ := newChecker(t, p)
		r := ch.Check(context.Background(), message(text))
		if r.Verdict != scopecheck.In || !r.Send() {
			t.Errorf("%q: verdict %q, want in", text, r.Verdict)
		}
		if p.calls != 0 {
			t.Errorf("%q: the classifier ran %d times, want 0", text, p.calls)
		}
	}
	// A path is no slash command: it goes to the classifier.
	p := &fakeProvider{text: "out - another topic"}
	ch, _ := newChecker(t, p)
	if r := ch.Check(context.Background(), message("/etc/hosts has a wrong line, fix it")); r.Verdict != scopecheck.Out || p.calls != 1 {
		t.Errorf("a message that starts with a path: verdict %q after %d calls, want out after 1", r.Verdict, p.calls)
	}
}

func TestTheClassifierAnswersInOutOrUnsureWithAReason(t *testing.T) {
	cases := []struct {
		answer string
		want   classify.Verdict
		reason string
		send   bool
	}{
		{"in - a fix of the settings page", scopecheck.In, "a fix of the settings page", true},
		{"out - asks for a billing export", scopecheck.Out, "asks for a billing export", false},
		{"unsure - too short to tell", scopecheck.Unsure, "too short to tell", true},
	}
	for _, tc := range cases {
		p := &fakeProvider{text: tc.answer}
		ch, _ := newChecker(t, p)
		r := ch.Check(context.Background(), scopecheck.Input{
			Session:          "s1",
			Scope:            "Ticket #12: Add a dark mode to the settings page",
			Message:          "Also export the invoices as CSV.",
			LastAgentMessage: "Dark mode is in. Should I add a toggle to the header too?",
		})
		if r.Verdict != tc.want || r.Reason != tc.reason || r.Send() != tc.send {
			t.Errorf("answer %q: %+v, want %q with reason %q, send %v", tc.answer, r, tc.want, tc.reason, tc.send)
		}
		if r.By != "fake" || r.ID == "" {
			t.Errorf("answer %q: by %q, ID %q; want the classifier and its record", tc.answer, r.By, r.ID)
		}
		if p.lastInstruction != scopecheck.Instruction {
			t.Errorf("the classifier got the instruction %q, want the Scope check's", p.lastInstruction)
		}
		for _, part := range []string{"Ticket #12: Add a dark mode", "Should I add a toggle", "export the invoices"} {
			if !strings.Contains(p.lastMessage, part) {
				t.Errorf("the classifier read %q, which lacks %q", p.lastMessage, part)
			}
		}
	}
}

func TestALongAgentMessageIsCutToItsEnd(t *testing.T) {
	p := &fakeProvider{text: "in - answers the question"}
	ch, _ := newChecker(t, p)
	long := strings.Repeat("A long report line about the settings page. ", 500) + "Which colour for the toggle, blue or grey?"
	in := message("grey")
	in.LastAgentMessage = long
	ch.Check(context.Background(), in)

	if !strings.Contains(p.lastMessage, "Which colour for the toggle, blue or grey?") {
		t.Errorf("the classifier read no question at the end of the Agent's message")
	}
	// The cap is 2 KiB; the scope, the message and the headings add little.
	if len(p.lastMessage) > 3<<10 || len(p.lastMessage) >= len(long) {
		t.Errorf("the classifier read %d bytes for a %d-byte Agent message, want it cut to about 2 KiB", len(p.lastMessage), len(long))
	}
}

func TestAFailedCheckIsIn(t *testing.T) {
	cases := map[string]*fakeProvider{
		"the command fails":              {err: errors.New("claude: not logged in")},
		"an answer of none of the three": {text: "maybe - it's close"},
		"an empty answer":                {text: ""},
	}
	for name, p := range cases {
		ch, _ := newChecker(t, p)
		r := ch.Check(context.Background(), message("Export the invoices as CSV."))
		if r.Verdict != scopecheck.In || !r.Send() || r.Reason == "" || r.Err == nil {
			t.Errorf("%s: %+v, want in with a reason and the error", name, r)
		}
		if p.calls != 1 {
			t.Errorf("%s: %d calls, want 1", name, p.calls)
		}
	}
}

func TestACheckThatRunsOutOfTimeIsIn(t *testing.T) {
	if scopecheck.Timeout >= classify.Timeout {
		t.Errorf("the check's timeout %v is not shorter than the turn-end one, %v", scopecheck.Timeout, classify.Timeout)
	}
	// The call gets the check's timeout.
	p := &fakeProvider{text: "in - same page"}
	ch, _ := newChecker(t, p)
	before := time.Now()
	ch.Check(context.Background(), message("Make the toggle round."))
	if left := p.lastDeadline.Sub(before); left <= 0 || left > scopecheck.Timeout+time.Second {
		t.Errorf("the call had %v to answer, want %v", left, scopecheck.Timeout)
	}
	// A hung classifier: the wait ends with the timeout, here a short one,
	// and the message is in.
	hung := &fakeProvider{block: true}
	ch, _ = newChecker(t, hung)
	r := ch.WithTimeout(50*time.Millisecond).Check(context.Background(), message("Export the invoices as CSV."))
	if r.Verdict != scopecheck.In || !strings.Contains(r.Reason, "deadline") {
		t.Errorf("a hung classifier: %+v, want in, with the timeout as the reason", r)
	}
}

func TestWithoutAClassifierEveryMessageIsIn(t *testing.T) {
	r := scopecheck.New(nil).Check(context.Background(), message("Export the invoices as CSV."))
	if r.Verdict != scopecheck.In || r.ID != "" || r.By != "rule:no-classifier" {
		t.Errorf("%+v, want in by rule with no call", r)
	}
}

func TestEachCallIsRecordedUnderTheScopeKind(t *testing.T) {
	p := &fakeProvider{text: "out - another topic"}
	ch, c := newChecker(t, p)
	ch.Check(context.Background(), message("Export the invoices as CSV."))
	ch.Check(context.Background(), message("Rename the billing table."))
	ch.Check(context.Background(), message("/code-review")) // a rule: no call, no record

	s, err := c.StatsOf(scopecheck.Kind)
	if err != nil {
		t.Fatal(err)
	}
	if s.Calls != 2 || s.InputTokens != 600 || s.OutputTokens != 24 || s.MeanLatencyMS <= 0 {
		t.Errorf("Scope check stats %+v, want 2 measured calls", s)
	}
	if s.CostUSD < 0.00059 || s.CostUSD > 0.00061 {
		t.Errorf("cost %v, want 0.0006", s.CostUSD)
	}
	turnEnd, err := c.Stats()
	if err != nil {
		t.Fatal(err)
	}
	if turnEnd.Calls != 0 || turnEnd.CostUSD != 0 {
		t.Errorf("turn-end totals %+v, want them untouched", turnEnd)
	}
}
