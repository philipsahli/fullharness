package scopecheck_test

import (
	"context"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/philipsahli/fullharness/internal/classify"
	"github.com/philipsahli/fullharness/internal/scopecheck"
)

func TestTheReplaySetCoversEveryGroup(t *testing.T) {
	cases, err := scopecheck.ReplaySet()
	if err != nil {
		t.Fatal(err)
	}
	if len(cases) < 40 {
		t.Errorf("%d messages, want at least 40", len(cases))
	}
	groups := map[string]int{}
	for i, c := range cases {
		groups[c.Group]++
		if strings.TrimSpace(c.Scope) == "" || strings.TrimSpace(c.Message) == "" {
			t.Errorf("message %d has no scope or no message: %+v", i+1, c)
		}
		if c.Want != scopecheck.In && c.Want != scopecheck.Out {
			t.Errorf("message %d expects %q, want in or out", i+1, c.Want)
		}
		if strings.HasPrefix(strings.TrimSpace(c.Message), "/") {
			t.Errorf("message %d is a slash command, which a rule decides: it measures nothing", i+1)
		}
	}
	// The five of #572, and the four of a Ticket's Session, whose scope is
	// its whole Feature (#578).
	want := []string{"inside", "other-topic", "reply", "follow-up", "rework",
		"ticket-sibling", "ticket-rework", "ticket-review-fix", "ticket-other-feature"}
	for _, g := range want {
		if groups[g] < 4 {
			t.Errorf("group %s has %d messages, want at least 4", g, groups[g])
		}
	}
	if len(groups) != len(want) {
		t.Errorf("groups %v, want the %d named in #572 and #578", groups, len(want))
	}
}

// A question-and-reply pair is a message after an Agent message that ends
// with a question (#579). The set needs replies that name nothing of the
// scope, one-word ones among them, and messages that ignore the question
// and ask for other work.
func TestTheReplaySetHasQuestionAndReplyPairs(t *testing.T) {
	cases, err := scopecheck.ReplaySet()
	if err != nil {
		t.Fatal(err)
	}
	var replies, oneWord, ignored int
	for _, c := range cases {
		if !strings.HasSuffix(strings.TrimSpace(c.Last), "?") {
			continue
		}
		switch {
		case c.Group == "reply" && c.Want == scopecheck.In:
			replies++
			if len(strings.Fields(c.Message)) == 1 {
				oneWord++
			}
		case c.Group == "other-topic" && c.Want == scopecheck.Out:
			ignored++
		}
	}
	if replies < 10 || oneWord < 3 || ignored < 3 {
		t.Errorf("%d replies to a question (%d of one word), %d messages that ignore one; want at least 10 (3), 3",
			replies, oneWord, ignored)
	}
}

// byTopic answers out when the user's message names invoices, in otherwise.
type byTopic struct{}

func (byTopic) Name() string { return "by topic" }

func (byTopic) Classify(_ context.Context, _, message string) (classify.Answer, error) {
	_, user, _ := strings.Cut(message, "The user's new message:")
	answer := "same topic - in"
	switch {
	case strings.Contains(user, "invoices"):
		answer = "invoices - out"
	case strings.Contains(user, "garble"):
		answer = "no idea"
	}
	return classify.Answer{Text: answer, InputTokens: 400, OutputTokens: 10, CostUSD: 0.001}, nil
}

func TestTheReplayReportsAgreementLatencyAndCost(t *testing.T) {
	c, err := classify.New(byTopic{}, t.TempDir(), slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	scope := "Add a dark mode to the settings page"
	cases := []scopecheck.Case{
		{Group: "inside", Scope: scope, Message: "Make the toggle round.", Want: scopecheck.In},
		{Group: "other-topic", Scope: scope, Message: "Export the invoices as CSV.", Want: scopecheck.Out},
		// got in: missed
		{Group: "other-topic", Scope: scope, Message: "Rename the billing table.", Want: scopecheck.Out},
		// got out: wrongly held back
		{Group: "reply", Scope: scope, Message: "The invoices one.", Last: "Which page first?", Want: scopecheck.In},
		// a failed check: in
		{Group: "follow-up", Scope: scope, Message: "garble", Want: scopecheck.In},
	}
	rep, err := scopecheck.Replay(context.Background(), c, cases)
	if err != nil {
		t.Fatal(err)
	}
	if len(rep.Cases) != 5 || rep.Agree != 3 {
		t.Errorf("%d cases, %d agree; want 5 and 3", len(rep.Cases), rep.Agree)
	}
	if rep.HeldBack != 1 || rep.Missed != 1 || rep.Failed != 1 {
		t.Errorf("held back %d, missed %d, failed %d; want 1 each", rep.HeldBack, rep.Missed, rep.Failed)
	}
	// A failed check keeps the raw answer, so the report can show why.
	if err := rep.Cases[4].Got.Err; err == nil || !strings.Contains(err.Error(), `"no idea"`) {
		t.Errorf("the garbled check's error %v lacks the raw answer", err)
	}
	if rep.CostPerCheck < 0.00099 || rep.CostPerCheck > 0.00101 {
		t.Errorf("cost per check %v, want 0.001", rep.CostPerCheck)
	}
	if rep.Median <= 0 || rep.P95 < rep.Median {
		t.Errorf("median %v, p95 %v; want both measured, p95 at least the median", rep.Median, rep.P95)
	}
	for _, rc := range rep.Cases {
		if rc.Latency <= 0 || rc.Latency > time.Minute {
			t.Errorf("case %q: latency %v", rc.Message, rc.Latency)
		}
	}
}

// The replay reports what fh does with each message, so a call gets the
// same time as in fh: a check that runs out of it is in, as in fh, and
// counts as over the timeout.
func TestTheReplayGivesEachCallTheChecksTimeout(t *testing.T) {
	p := &fakeProvider{text: "invoices - out"}
	c, err := classify.New(p, t.TempDir(), slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	before := time.Now()
	if _, err := scopecheck.Replay(context.Background(), c, []scopecheck.Case{
		{Group: "other-topic", Scope: "Add a dark mode", Message: "Export the invoices as CSV.", Want: scopecheck.Out},
	}); err != nil {
		t.Fatal(err)
	}
	if left := p.lastDeadline.Sub(before); left <= 0 || left > scopecheck.Timeout+time.Second {
		t.Errorf("the call had %v to answer, want the check's %v", left, scopecheck.Timeout)
	}
}

// A check that ran out of time counts as timed out, not also as failed, so
// the report lists it once.
func TestATimedOutCheckCountsOnce(t *testing.T) {
	// The provider reports the deadline at once, as a command does that the
	// deadline ended; waiting out the 30 s Timeout would only slow the test.
	p := &fakeProvider{err: context.DeadlineExceeded}
	c, err := classify.New(p, t.TempDir(), slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	rep, err := scopecheck.Replay(context.Background(), c, []scopecheck.Case{
		{Group: "inside", Scope: "Add a dark mode", Message: "Make the toggle round.", Want: scopecheck.In},
		{Group: "inside", Scope: "Add a dark mode", Message: "Make the toggle blue.", Want: scopecheck.In},
	})
	if err != nil {
		t.Fatal(err)
	}
	if rep.OverTimeout != 2 || rep.Failed != 0 {
		t.Errorf("timed out %d, failed %d; want 2 and 0", rep.OverTimeout, rep.Failed)
	}
	for _, rc := range rep.Cases {
		if !rc.TimedOut || rc.Got.Verdict != scopecheck.In {
			t.Errorf("case %q: timed out %v, verdict %q; want timed out and in", rc.Message, rc.TimedOut, rc.Got.Verdict)
		}
	}
}

func TestPercentile(t *testing.T) {
	ms := func(n ...int) []time.Duration {
		var d []time.Duration
		for _, v := range n {
			d = append(d, time.Duration(v)*time.Millisecond)
		}
		return d
	}
	cases := []struct {
		in   []time.Duration
		p    int
		want time.Duration
	}{
		{ms(3, 1, 2), 50, 2 * time.Millisecond},
		{ms(1, 2, 3, 4), 50, 2 * time.Millisecond},
		{ms(1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 16, 17, 18, 19, 20), 95, 19 * time.Millisecond},
		{ms(5), 95, 5 * time.Millisecond},
		{nil, 50, 0},
	}
	for _, tc := range cases {
		if got := scopecheck.Percentile(tc.in, tc.p); got != tc.want {
			t.Errorf("p%d of %v: %v, want %v", tc.p, tc.in, got, tc.want)
		}
	}
}
