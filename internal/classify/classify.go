// Package classify decides how a Session's turn ended, for Autopilot
// (ADR-0010): is the Agent asking the user something, done, stuck, or did
// its review find changes to make? Rules
// decide when they can; otherwise a Provider reads the Agent's last message.
// Every Provider call is recorded, with its latency and cost, in a replay
// set that also counts the user's overrides.
//
// The turn-end call is one Kind. A caller with another question for the
// same Provider defines its own Kind and calls Ask; its records sit in the
// same file under the Kind's name.
package classify

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// MaxMessage caps how much of the Agent's last message the provider reads
// and the replay set keeps. A turn's question or result is at its end, so
// the end is kept. One unbounded message would also make the set unreadable.
const MaxMessage = 8 << 10

// Timeout bounds one provider call. A hung call (a login prompt, no
// network) becomes Unsure, a Stop point, instead of holding the turn end.
const Timeout = time.Minute

// Verdict is how a turn ended.
type Verdict string

const (
	Asking Verdict = "asking" // the Agent asks a question or waits for a decision
	Done   Verdict = "done"   // the Agent finished and needs nothing
	Stuck  Verdict = "stuck"  // the Agent failed or can't go on
	// Changes: the Agent reviewed code and found problems to fix. After a
	// code review Autopilot starts a Rework round (#113); after anything
	// else it is a Stop point.
	Changes Verdict = "changes"
	// Unsure: no rule decided and the Provider failed or gave another
	// answer. Autopilot stops and asks the user.
	Unsure Verdict = "unsure"
)

// Input is one turn end.
type Input struct {
	Session string
	// StopReason is ACP's stop reason (end_turn, cancelled, max_tokens,
	// refusal, ...); empty when Err is set.
	StopReason string
	Err        string // the Agent refused the turn with this error
	// PendingPermission: the Session still waits on a permission request.
	PendingPermission bool
	Message           string // the Agent's last message in the turn
}

// Result is a classified turn end.
type Result struct {
	Verdict Verdict
	// By is "rule:<name>" or the Provider's name.
	By string
	// ID names the recorded Provider call, for Override; empty when a rule
	// decided.
	ID string
	// Reason is the Provider's reason, for a Kind that asks for one; it may
	// be empty.
	Reason string
	// Text is the answer of a kind without Verdicts, without surrounding
	// space; empty for every other call.
	Text string
}

// StopPoint reports whether Autopilot waits for the user here: everything
// but done does.
func (r Result) StopPoint() bool { return r.Verdict != Done }

// Answer is what a Provider said, with what it reports of its cost; zero
// where it reports nothing.
type Answer struct {
	Text         string
	InputTokens  int
	OutputTokens int
	CostUSD      float64
}

// Provider answers an instruction about a message. Its answer should be one
// of the verdicts the instruction names; Classifier checks.
type Provider interface {
	Name() string
	Classify(ctx context.Context, instruction, message string) (Answer, error)
}

// Kind is one kind of call to the Provider: what it asks and which answers
// it takes. The kinds share the Provider, the record file and the handling
// of a failed or hung call.
type Kind struct {
	// Name is what a record of this kind is filed under. Changing it
	// orphans the records written so far.
	Name        string
	Instruction string
	// Verdicts are the answers the kind takes, in lower case. Any other
	// answer is ErrAnswer. A kind without Verdicts asks for text, such as a
	// Session's Purpose (#573): any answer but an empty one goes back in
	// Result.Text, with an empty Verdict.
	Verdicts []Verdict
	// Timeout bounds one call; zero means Timeout.
	Timeout time.Duration
	// Reason: the answer is a reason, then the verdict as its last word, as
	// in "asks about the billing page - out"; parse says what it reads.
	// Without Reason the answer is one word and nothing more.
	Reason bool
}

// TurnEnd is the call Classify makes when no rule decides (ADR-0010). A
// record without a kind is a TurnEnd record: it was the only kind before
// #569.
var TurnEnd = Kind{
	Name:        "turn-end",
	Instruction: Instruction,
	Verdicts:    []Verdict{Asking, Done, Stuck, Changes},
	Timeout:     Timeout,
}

// ErrAnswer is what Ask returns when the Provider answered, but with none
// of the Kind's Verdicts. Ask wraps it with the answer, quoted.
var ErrAnswer = errors.New("the classifier's answer is not one of the kind's verdicts")

// maxAnswerInError caps the answer an ErrAnswer quotes. An answer's verdict
// is at its end, so the end is kept.
const maxAnswerInError = 300

// Errors Override returns.
var (
	ErrNoCall  = errors.New("no such classifier call")
	ErrVerdict = errors.New("an override is asking, done, stuck or changes")
)

// Classifier is the rules plus one Provider, recording each Provider call.
type Classifier struct {
	provider Provider
	set      *replaySet
	log      *slog.Logger
}

// New returns a Classifier that records its calls in dir (fh's local
// state folder) and logs what it can't record to log.
func New(p Provider, dir string, log *slog.Logger) (*Classifier, error) {
	set, err := openReplaySet(dir)
	if err != nil {
		return nil, err
	}
	return &Classifier{provider: p, set: set, log: log}, nil
}

// Classify decides how the turn ended. It never fails: whatever goes wrong
// is Unsure, a Stop point.
func (c *Classifier) Classify(ctx context.Context, in Input) Result {
	if v, rule := decideByRule(in); rule != "" {
		return Result{Verdict: v, By: "rule:" + rule}
	}
	// The error says why the verdict is Unsure; a turn end only needs to
	// know that it is, and the record keeps the Provider's error.
	r, _ := c.Ask(ctx, TurnEnd, in.Session, in.Message)
	return r
}

// Ask makes one call of kind k about message and records it under k.Name.
// The verdict is one of k.Verdicts and the error nil, or the verdict is
// Unsure and the error says why: the Provider failed or ran out of time,
// its answer was none of k.Verdicts (ErrAnswer, also when Unsure is one of
// them, so a caller tells a garbled answer from an unsure one), or ctx
// ended. session is
// the Session the message is from, for the record; it may be empty.
func (c *Classifier) Ask(ctx context.Context, k Kind, session, message string) (Result, error) {
	message = Tail(message, MaxMessage)
	timeout := k.Timeout
	if timeout <= 0 {
		timeout = Timeout
	}
	parent := ctx
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	start := time.Now()
	a, err := c.provider.Classify(ctx, k.Instruction, message)
	if parent.Err() != nil {
		// The caller gave up (fh is closing): there's no answer to measure,
		// and the record is left alone (#68).
		return Result{Verdict: Unsure, By: c.provider.Name()}, parent.Err()
	}
	verdict, reason, answered := k.parse(a.Text)
	call := call{
		ID:           newID(),
		Kind:         k.Name,
		Time:         start.UTC(),
		Session:      session,
		Provider:     c.provider.Name(),
		Message:      message,
		Answer:       a.Text,
		Verdict:      verdict,
		LatencyMS:    time.Since(start).Milliseconds(),
		InputTokens:  a.InputTokens,
		OutputTokens: a.OutputTokens,
		CostUSD:      a.CostUSD,
	}
	switch {
	case err != nil:
		call.Verdict, call.Error, reason = Unsure, err.Error(), ""
	case !answered:
		// The raw answer, quoted onto one line, says why it didn't parse.
		err = fmt.Errorf("%s: %w: %q", k.Name, ErrAnswer, Tail(a.Text, maxAnswerInError))
	}
	if call.LatencyMS == 0 {
		call.LatencyMS = 1 // under a millisecond still took time; 0 reads as unmeasured
	}
	// A record that can't be written loses a measurement, not the verdict.
	if err := c.set.addCall(call); err != nil {
		c.log.Error("record classifier call failed", "err", err)
	}
	r := Result{Verdict: call.Verdict, By: call.Provider, ID: call.ID, Reason: reason}
	if len(k.Verdicts) == 0 && err == nil {
		r.Text = strings.TrimSpace(a.Text)
	}
	return r, err
}

// decideByRule returns the verdict and the rule's name, or "" when no rule
// decides. These are facts about the turn; Autopilot adds its own about the
// tracker (a new Spec, an open PR) before it asks the Classifier.
func decideByRule(in Input) (Verdict, string) {
	switch {
	case in.PendingPermission:
		return Asking, "permission"
	case in.Err != "":
		return Stuck, "error"
	case in.StopReason == "cancelled":
		return Asking, "cancelled" // the user stopped the turn and takes over
	case in.StopReason == "refusal" || in.StopReason == "max_tokens":
		return Stuck, in.StopReason
	case strings.TrimSpace(in.Message) == "":
		return Unsure, "no-message"
	}
	return "", ""
}

// Tail returns the last max bytes of s, from a rune boundary. The Scope
// check cuts the Agent's last message with it too.
func Tail(s string, max int) string {
	if len(s) <= max {
		return s
	}
	s = s[len(s)-max:]
	for len(s) > 0 && !utf8.RuneStart(s[0]) {
		s = s[1:]
	}
	return s
}

// parse reads a provider's answer: one of the kind's verdicts, any case,
// with surrounding space and a full stop allowed; anything else is Unsure.
// For a kind without verdicts, any text is the empty Verdict and no text is
// Unsure. ok is false when the answer is none of the verdicts, also for a
// kind that takes Unsure as one.
//
// For a kind with a Reason, the verdict is the last word of a line, and
// that word either stands alone on its line or follows a separator: a
// colon, an en or em dash, or a hyphen with a space or the line's start
// before it. Any Unicode space, or none, may sit between the separator
// and the verdict, and the verdict may be wrapped in markdown, quotes or
// brackets and end in a full stop or "!". Without a separator a reason
// that ends in a verdict word ("check it out", "stand-in") is no answer.
// The verdict's line is the last line that has one; lines after it are a
// note and dropped. Two lines with different verdicts are no answer. The
// reason is the lines before the verdict's line and the text before its
// separator, without a trailing ".", "," or ";", and with each run of
// space, line breaks too, made one space.
func (k Kind) parse(text string) (v Verdict, reason string, ok bool) {
	text = strings.TrimSpace(text)
	if len(k.Verdicts) == 0 {
		if text == "" {
			return Unsure, "", false
		}
		return "", "", true
	}
	if !k.Reason {
		v := Verdict(strings.ToLower(strings.TrimSuffix(text, ".")))
		if slices.Contains(k.Verdicts, v) {
			return v, "", true
		}
		return Unsure, "", false
	}
	lines := strings.Split(text, "\n")
	at := -1
	for i := len(lines) - 1; i >= 0; i-- {
		lv, before, found := k.lineVerdict(lines[i])
		if !found {
			continue
		}
		if at < 0 {
			at, v, reason = i, lv, before
		} else if lv != v {
			return Unsure, "", false
		}
	}
	if at < 0 {
		return Unsure, "", false
	}
	reason = strings.Join(append(slices.Clone(lines[:at]), reason), "\n")
	reason = strings.TrimRightFunc(reason, func(r rune) bool { return unicode.IsSpace(r) || strings.ContainsRune(".,;", r) })
	return v, strings.Join(strings.Fields(reason), " "), true
}

// wrappers may stand around a Reason kind's verdict: markdown, quotes and
// brackets.
const wrappers = "*_`\"'“”‘’()[]"

// lineVerdict reads one line of a Reason kind's answer. found is true when
// the line ends in one of k's verdicts, as parse describes; before is the
// line up to the separator, without it.
func (k Kind) lineVerdict(line string) (v Verdict, before string, found bool) {
	line = strings.TrimRightFunc(line, func(r rune) bool {
		return unicode.IsSpace(r) || r == '.' || r == '!' || strings.ContainsRune(wrappers, r)
	})
	start := len(strings.TrimRightFunc(line, unicode.IsLetter))
	v = Verdict(strings.ToLower(line[start:]))
	if !slices.Contains(k.Verdicts, v) {
		return "", "", false
	}
	rest := strings.TrimRightFunc(line[:start], func(r rune) bool { return unicode.IsSpace(r) || strings.ContainsRune(wrappers, r) })
	if rest == "" {
		return v, "", true // the verdict alone on its line
	}
	sep, size := utf8.DecodeLastRuneInString(rest)
	before = rest[:len(rest)-size]
	switch sep {
	case ':', '–', '—':
		return v, before, true
	case '-':
		// "stand-in" has a hyphen, "reason -in" a separator.
		prev, _ := utf8.DecodeLastRuneInString(before)
		if before == "" || unicode.IsSpace(prev) {
			return v, before, true
		}
	}
	return "", "", false
}

// valid reports whether v is one of the four turn-end answers; Unsure is
// not one.
func (v Verdict) valid() bool { return slices.Contains(TurnEnd.Verdicts, v) }

// Provider names the Classifier's Provider.
func (c *Classifier) Provider() string { return c.provider.Name() }

// Override records that the user decided the turn end differently, or
// confirms the verdict when v equals it. Only a turn-end call has an
// override: the ID of a call of another kind is ErrNoCall.
func (c *Classifier) Override(id string, v Verdict) error {
	if !v.valid() {
		return ErrVerdict
	}
	return c.set.addOverride(id, v)
}

// Button records the button the user clicked on the result of call id, of
// any kind: for a Scope check, what they did with the message it held back
// (#574). The ID of no recorded call is ErrNoCall.
func (c *Classifier) Button(id, button string) error {
	return c.set.addButton(id, button)
}

// Stats sums up the recorded calls.
type Stats struct {
	Calls         int     `json:"calls"`
	Errors        int     `json:"errors"`    // the Provider failed
	Unsure        int     `json:"unsure"`    // includes Errors
	Overrides     int     `json:"overrides"` // the user decided differently from a definite verdict
	Resolved      int     `json:"resolved"`  // Stop points on unsure calls the user decided; no override
	MeanLatencyMS int64   `json:"meanLatencyMs"`
	InputTokens   int     `json:"inputTokens"`
	OutputTokens  int     `json:"outputTokens"`
	CostUSD       float64 `json:"costUsd"`
}

// Stats reads the replay set and sums up its turn-end calls. These are the
// totals fh shows; a call of another kind does not change them.
func (c *Classifier) Stats() (Stats, error) { return c.StatsOf(TurnEnd) }

// StatsOf sums up the recorded calls of kind k.
func (c *Classifier) StatsOf(k Kind) (Stats, error) {
	calls, err := c.set.readKind(k.Name)
	if err != nil {
		return Stats{}, err
	}
	var s Stats
	var latency int64
	for _, rec := range calls {
		s.Calls++
		if rec.Error != "" {
			s.Errors++
		}
		if rec.Verdict == Unsure {
			s.Unsure++
		}
		switch {
		case rec.Verdict == Unsure && rec.Override != "":
			s.Resolved++
		case rec.want() != rec.Verdict:
			s.Overrides++
		}
		latency += rec.LatencyMS
		s.InputTokens += rec.InputTokens
		s.OutputTokens += rec.OutputTokens
		s.CostUSD += rec.CostUSD
	}
	if s.Calls > 0 {
		s.MeanLatencyMS = latency / int64(s.Calls)
	}
	return s, nil
}

// ReplayCase is one recorded message run through another Provider.
type ReplayCase struct {
	ID      string
	Message string
	Want    Verdict // the user's override, else the recorded verdict
	Got     Verdict
}

// Replay is how another Provider does on the replay set.
type Replay struct {
	Provider string
	Cases    []ReplayCase
	Agree    int
}

// Replay runs every recorded turn-end message with a definite verdict
// through p and compares, to measure p before switching to it. It records
// nothing.
func (c *Classifier) Replay(ctx context.Context, p Provider) (Replay, error) {
	calls, err := c.set.readKind(TurnEnd.Name)
	if err != nil {
		return Replay{}, err
	}
	rep := Replay{Provider: p.Name()}
	for _, rec := range calls {
		want := rec.want()
		if want == Unsure {
			continue // nothing to compare against
		}
		got := Unsure
		callCtx, cancel := context.WithTimeout(ctx, TurnEnd.Timeout)
		if a, err := p.Classify(callCtx, TurnEnd.Instruction, rec.Message); err == nil {
			got, _, _ = TurnEnd.parse(a.Text)
		}
		cancel()
		rep.Cases = append(rep.Cases, ReplayCase{ID: rec.ID, Message: rec.Message, Want: want, Got: got})
		if got == want {
			rep.Agree++
		}
	}
	return rep, nil
}

func newID() string {
	b := make([]byte, 8)
	_, _ = rand.Read(b) // crypto/rand.Read never fails on supported platforms
	return hex.EncodeToString(b)
}
