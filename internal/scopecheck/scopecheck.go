// Package scopecheck is the Scope check of Spec #510: before fh sends a
// message the user typed, it asks whether the message belongs to the
// Session's scope. Rules decide first; otherwise the [classifier] command of
// ADR-0010 answers, as its own kind of call. A check that fails never holds
// a message back: only a definite "out" does.
package scopecheck

import (
	"context"
	"fmt"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/philipsahli/fullharness/internal/classify"
)

// Timeout bounds one check; a check that runs out of time counts as in.
// The user waits for it before the message goes out, so it is half the
// turn-end classify.Timeout. Measured with make scope-replay on 2026-12-06
// (default claude -p with Haiku, 2 runs of 50 messages, a busy machine):
// median 5.5 and 6.5 s, 95th percentile 25.5 and 24.8 s, and 8 and 9 calls
// over 15 s. 30 s is the 95th percentile rounded up, so about 1 check in 20
// runs out of time and lets its message through (#572, comment on #510).
const Timeout = 30 * time.Second

// The verdicts of a check.
const (
	In     classify.Verdict = "in"     // the message belongs to the scope
	Out    classify.Verdict = "out"    // the message is work on another topic
	Unsure classify.Verdict = "unsure" // the classifier can't tell
)

// Instruction is what the classifier is asked. Replies and short follow-ups
// are named because they have no topic of their own: read without the
// Agent's last message they would look off-topic. fh does not record that
// the Agent asked a question (#579), so an answer to a question in the last
// message is in whatever words it uses. New work on another topic is out
// even after "anything else?": a first wording of #579 let "Yes: make the
// dashboard load faster" through after that question.
//
// The reason comes before the verdict: asked for the verdict first, the
// model answered "in" to 4 messages its own reason called outside the
// scope; with the reason first, it got all 4 right in 2 runs of make
// scope-replay (#630). The lines that say what each verdict means start
// with "The last word is", not with the verdict, so no line shows a
// verdict-first pattern the model could copy.
const Instruction = `You check whether a user's new message to a coding agent belongs to the work of the agent's session. You get the session's scope, the agent's last message if there is one, and the user's new message.
Answer on one line: a reason of at most 12 words, then " - " and one word, in, out or unsure, as the last word.
The last word is in when the message is about the work the scope names: that work, its tests, docs, fixes, review findings, rework, or another part of the same feature; or when it answers a question in the agent's last message, whatever words it uses, even one word ("yes", "the second one", "use Postgres"); or when it is a short follow-up to it ("do that", "go on").
The last word is out when the message asks for new work on a topic the scope does not cover, also when it starts with "yes" or follows "anything else?".
The last word is unsure when you can't tell.`

// Kind is the Scope check's kind of classifier call. Its records sit in
// classifier.jsonl under its name, apart from the turn-end totals.
var Kind = classify.Kind{
	Name:        "scope",
	Instruction: Instruction,
	Verdicts:    []classify.Verdict{In, Out, Unsure},
	Timeout:     Timeout,
	Reason:      true,
}

// Caps of the parts of one call, in bytes. Together they stay under
// classify.MaxMessage, which would otherwise cut the scope off the front.
const (
	maxScope   = 2 << 10
	maxLast    = 2 << 10
	maxMessage = 3 << 10
)

// Input is one message the user typed.
type Input struct {
	Session string // the Session the message is for, for the record
	// Scope is what the Session is for: the Purpose line, or a Feature's
	// Spec title and its Tickets' titles.
	Scope   string
	Message string
	// LastAgentMessage is the Agent's last message, if any. It is context
	// only: it lets a reply or "yes, do that" read as in.
	LastAgentMessage string
}

// Result is a checked message.
type Result struct {
	Verdict classify.Verdict
	// Reason is one line: the classifier's reason, or why the check did not
	// decide.
	Reason string
	// By is "rule:<name>" or the classifier's name.
	By string
	// ID names the recorded classifier call; empty when no call was made.
	ID string
	// Err says why the classifier did not decide: it failed, ran out of
	// time, or answered none of the three verdicts. The verdict is then in.
	Err error
}

// Send reports whether the message goes out: everything but out does.
func (r Result) Send() bool { return r.Verdict != Out }

// Checker runs the Scope check.
type Checker struct {
	classifier *classify.Classifier
	kind       classify.Kind
}

// New returns a Checker that asks c, which must not be nil. With the check
// off fh builds no Checker at all (app.scopeChecker).
func New(c *classify.Classifier) *Checker {
	return &Checker{classifier: c, kind: Kind}
}

// WithTimeout returns a copy of ch whose calls have d to answer. The replay
// uses it to measure calls that Timeout would cut short.
func (ch *Checker) WithTimeout(d time.Duration) *Checker {
	out := *ch
	out.kind.Timeout = d
	return &out
}

// Button is what the user clicked on a refused message (#574): the action
// of POST /api/sessions/{id}/refused, and the record that goes against the
// check that refused the message.
type Button string

const (
	DoItHere Button = "do-it-here" // the message was sent as typed
	Dismiss  Button = "dismiss"    // the text went back to the composer
	// StartNewSession: the message started a new Session (#576).
	StartNewSession Button = "start-new-session"
)

// Clicked records that the user clicked b on the message that check id
// refused. A message a rule decided has no recorded check, so nothing is.
func (ch *Checker) Clicked(id string, b Button) error {
	if id == "" {
		return nil
	}
	return ch.classifier.Button(id, string(b))
}

// slashCommand is a message that starts with /name, where the name has no
// second slash: "/code-review" is one, "/etc/hosts is wrong" is not.
var slashCommand = regexp.MustCompile(`^/[A-Za-z][\w:.-]*(\s|$)`)

// IsSlashCommand reports whether msg, after leading space, is a slash
// command. A Purpose is not derived from one either (#573).
func IsSlashCommand(msg string) bool {
	return slashCommand.MatchString(strings.TrimSpace(msg))
}

// Check decides whether in.Message belongs to in.Scope. It never fails: a
// classifier that fails, runs out of time or answers something else is in.
func (ch *Checker) Check(ctx context.Context, in Input) Result {
	msg := strings.TrimSpace(in.Message)
	switch {
	case IsSlashCommand(msg):
		return Result{Verdict: In, Reason: "a slash command", By: "rule:slash-command"}
	case msg == "":
		return Result{Verdict: In, Reason: "an empty message", By: "rule:empty"}
	case strings.TrimSpace(in.Scope) == "":
		return Result{Verdict: In, Reason: "the Session has no scope", By: "rule:no-scope"}
	}
	r, err := ch.classifier.Ask(ctx, ch.kind, in.Session, prompt(in))
	if err != nil {
		return Result{Verdict: In, Reason: "the check failed: " + firstLine(err.Error()), By: r.By, ID: r.ID, Err: err}
	}
	return Result{Verdict: r.Verdict, Reason: r.Reason, By: r.By, ID: r.ID}
}

// prompt is what the classifier reads on stdin.
func prompt(in Input) string {
	last := strings.TrimSpace(in.LastAgentMessage)
	if last == "" {
		last = "(none)"
	}
	return fmt.Sprintf("Scope:\n%s\n\nThe agent's last message:\n%s\n\nThe user's new message:\n%s\n",
		head(strings.TrimSpace(in.Scope), maxScope),
		// A question or a result is at the end of a message.
		tail(last, maxLast),
		head(strings.TrimSpace(in.Message), maxMessage))
}

func head(s string, n int) string {
	if len(s) <= n {
		return s
	}
	// Cut before the rune that straddles n.
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n] + " …"
}

// tail is classify.Tail, marked as cut.
func tail(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return "… " + classify.Tail(s, n)
}

func firstLine(s string) string {
	line, _, _ := strings.Cut(s, "\n")
	return line
}
