package scopecheck

import (
	"bufio"
	"bytes"
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/philipsahli/fullharness/internal/classify"
)

// replaySet holds messages written for the replay, one JSON object a line.
// They are made up: nothing in them comes from a real repo or person.
//
//go:embed replayset.jsonl
var replaySet []byte

// Case is one message of the replay set with the verdict it should get.
type Case struct {
	// Group is the kind of message: inside, other-topic, reply, follow-up
	// or rework.
	Group   string           `json:"group"`
	Scope   string           `json:"scope"`
	Last    string           `json:"last,omitempty"` // the Agent's last message
	Message string           `json:"message"`
	Want    classify.Verdict `json:"want"`
}

// ReplaySet returns the replay set kept in the repo.
func ReplaySet() ([]Case, error) {
	var cases []Case
	sc := bufio.NewScanner(bytes.NewReader(replaySet))
	for n := 1; sc.Scan(); n++ {
		var c Case
		if err := json.Unmarshal(sc.Bytes(), &c); err != nil {
			return nil, fmt.Errorf("replayset.jsonl line %d: %w", n, err)
		}
		cases = append(cases, c)
	}
	return cases, sc.Err()
}

// CaseResult is one replayed message.
type CaseResult struct {
	Case
	Got     Result
	Latency time.Duration
	// TimedOut: the check ran out of Timeout. It counts in OverTimeout, not
	// in Failed.
	TimedOut bool
}

// Report is how the classifier did on a replay.
type Report struct {
	Cases []CaseResult
	Agree int
	// HeldBack: the message should go out and the check said out. This is
	// the mistake the user sees.
	HeldBack int
	// Missed: the message is off-topic and the check let it through.
	Missed int
	// Failed: the classifier failed or gave no usable answer, other than by
	// running out of time.
	Failed int
	// OverTimeout: calls that ran out of Timeout. The replay gives a call
	// the time fh gives it, so such a call is in, as in fh, and its latency
	// is Timeout.
	OverTimeout  int
	Median, P95  time.Duration
	CostPerCheck float64 // in USD, as the classifier reports it
}

// Replay runs cases through c and compares. The calls are recorded under
// Kind in c's folder, so give it a folder of its own.
func Replay(ctx context.Context, c *classify.Classifier, cases []Case) (Report, error) {
	before, err := c.StatsOf(Kind)
	if err != nil {
		return Report{}, err
	}
	ch := New(c)
	var rep Report
	var latencies []time.Duration
	for _, tc := range cases {
		start := time.Now()
		got := ch.Check(ctx, Input{Session: "replay", Scope: tc.Scope, Message: tc.Message, LastAgentMessage: tc.Last})
		d := time.Since(start)
		if ctx.Err() != nil {
			return Report{}, ctx.Err()
		}
		// The command's error does not always say it was the deadline (a
		// killed process reads "signal: killed"); the time does.
		timedOut := got.Err != nil && (d >= Timeout || errors.Is(got.Err, context.DeadlineExceeded))
		rep.Cases = append(rep.Cases, CaseResult{Case: tc, Got: got, Latency: d, TimedOut: timedOut})
		latencies = append(latencies, d)
		switch {
		case timedOut:
			rep.OverTimeout++
		case got.Err != nil:
			rep.Failed++
		}
		switch {
		case got.Verdict == tc.Want:
			rep.Agree++
		case got.Verdict == Out:
			rep.HeldBack++
		case tc.Want == Out:
			rep.Missed++
		}
	}
	after, err := c.StatsOf(Kind)
	if err != nil {
		return Report{}, err
	}
	if calls := after.Calls - before.Calls; calls > 0 {
		rep.CostPerCheck = (after.CostUSD - before.CostUSD) / float64(calls)
	}
	rep.Median, rep.P95 = Percentile(latencies, 50), Percentile(latencies, 95)
	return rep, nil
}

// Percentile returns the p-th percentile of d by nearest rank; 0 for none.
func Percentile(d []time.Duration, p int) time.Duration {
	if len(d) == 0 {
		return 0
	}
	s := slices.Clone(d)
	slices.Sort(s)
	rank := (p*len(s) + 99) / 100 // ceil(p/100 * n)
	return s[max(rank, 1)-1]
}
