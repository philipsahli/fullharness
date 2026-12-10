package app

import (
	"context"
	"log/slog"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/philipsahli/fullharness/internal/classify"
	"github.com/philipsahli/fullharness/internal/scopecheck"
	"github.com/philipsahli/fullharness/internal/session"
)

// purposeKind is the classifier call that derives a Session's Purpose from
// a message the user sent (#573). Its records sit under "purpose" in the
// classifier's record file, with latency and cost.
var purposeKind = classify.Kind{
	Name: "purpose",
	Instruction: `You read the first message a user sent to a coding agent. Answer with one line of at most 80 characters that says what the work is for, in the imperative, such as "Add dark mode to the settings page". ` +
		`Write only that line: no quotes, no full stop, no explanation.`,
	// Shorter than the turn-end call's minute: the line is only worth
	// showing while the user still looks at a new Session.
	Timeout: 30 * time.Second,
}

// maxDerivedPurpose is how many characters a derived Purpose keeps. It is
// shorter than session.MaxPurpose because it stands as the title of a rail
// row; a model that ignores the instruction's limit is cut.
const maxDerivedPurpose = 80

// derivePurpose asks c for a one-line Purpose for message, from Session id.
// The line is the answer's first line that has text, cut to
// maxDerivedPurpose characters. The error is the classifier's: it failed,
// ran out of time, or answered nothing.
func derivePurpose(ctx context.Context, c *classify.Classifier, id, message string) (string, error) {
	r, err := c.Ask(ctx, purposeKind, id, message)
	if err != nil {
		return "", err
	}
	return purposeLine(r.Text), nil
}

// widenKind is the classifier call that widens a Purpose after Do it here
// (#575). It is a kind of its own, not purposeKind with another input:
// its instruction reads two parts, and its records, with latency and
// cost, sit under "widen", apart from the first-message calls.
var widenKind = classify.Kind{
	Name: "widen",
	Instruction: `You read what a coding agent's session is for, its Purpose, and a message the user sent to it that the Purpose did not cover. ` +
		`Answer with one line of at most 80 characters that covers both the Purpose and the message, in the imperative, such as "Tidy the README and fix the billing page". ` +
		`When the Purpose is "(none)", the line covers the message alone. Write only that line: no quotes, no full stop, no explanation.`,
	Timeout: purposeKind.Timeout,
}

// maxWidenMessage caps the message a widening reads, in bytes. The
// classifier keeps the tail of a long input, which would cut the Purpose
// off its front.
const maxWidenMessage = 4 << 10

// widenPurpose asks c for one line that covers Purpose old (empty for
// none) and message, for Session id. The error is the classifier's.
func widenPurpose(ctx context.Context, c *classify.Classifier, id, old, message string) (string, error) {
	if old = strings.TrimSpace(old); old == "" {
		old = "(none)"
	}
	if message = strings.TrimSpace(message); len(message) > maxWidenMessage {
		message = strings.ToValidUTF8(message[:maxWidenMessage], "")
	}
	r, err := c.Ask(ctx, widenKind, id, "Purpose:\n"+old+"\n\nThe message:\n"+message+"\n")
	if err != nil {
		return "", err
	}
	return purposeLine(r.Text), nil
}

// purposeLine is the first line of text that isn't blank, with its runs of
// space made one, cut to maxDerivedPurpose characters with an ellipsis.
func purposeLine(text string) string {
	var line string
	for l := range strings.SplitSeq(text, "\n") {
		if line = strings.Join(strings.Fields(l), " "); line != "" {
			break
		}
	}
	if utf8.RuneCountInString(line) <= maxDerivedPurpose {
		return line
	}
	runes := []rune(line)
	return strings.TrimSpace(string(runes[:maxDerivedPurpose-1])) + "…"
}

// purposeClassifier is the classifier the Purpose calls use: c when
// config.toml has a [classifier] table, else nil. Without the table a
// derived or widened Purpose is never asked for (#573), as the Scope check
// is never run (scopeChecker): only the turn-end call falls back to
// claude -p.
func purposeClassifier(cfg config, c *classify.Classifier) *classify.Classifier {
	if !cfg.Classifier.set {
		return nil
	}
	return c
}

// purposes derives the Purpose of a Session that has none from the first
// message the user sends it: its starting prompt, or the first one sent
// from the composer. The call runs in the background, so no turn waits for
// it, and a failed call leaves the Session without a Purpose.
type purposes struct {
	// classifier is nil when config.toml has no [classifier] table
	// (purposeClassifier): then no Purpose is derived.
	classifier *classify.Classifier
	sessions   *session.Manager
	background func(func(context.Context))
	log        *slog.Logger

	mu sync.Mutex
	// asked holds the Sessions whose first message has been seen in this
	// run of fh. A Session restored after a restart is not in it, so a
	// Session that came back without a Purpose gets one from its next
	// message.
	asked map[string]bool
}

// sent tells p that the user sent text to Session sum. Only the first
// message of a Session with no Purpose and no Ticket, Spec or Idea starts a
// call: any of those gives the Session its Purpose instead. A slash command
// says nothing about the work and does not count as the first message.
func (p *purposes) sent(sum session.Summary, text string) {
	if p.classifier == nil || strings.TrimSpace(text) == "" || scopecheck.IsSlashCommand(text) ||
		sum.Link != nil || sum.Idea != "" || sum.PurposeSource != "" {
		return
	}
	p.mu.Lock()
	first := !p.asked[sum.ID]
	if p.asked == nil {
		p.asked = map[string]bool{}
	}
	p.asked[sum.ID] = true
	p.mu.Unlock()
	if !first {
		return
	}
	p.background(func(ctx context.Context) {
		line, err := derivePurpose(ctx, p.classifier, sum.ID, text)
		if err != nil {
			p.log.Info("no Purpose derived", "session", sum.ID, "err", err)
			return
		}
		_ = p.sessions.DerivedPurpose(sum.ID, line) // fails only for a Session closed meanwhile
	})
}

// sentTo is sent for Session id, as the Session is now.
func (p *purposes) sentTo(id, text string) {
	for _, sum := range p.sessions.List() {
		if sum.ID == id {
			p.sent(sum, text)
			return
		}
	}
}
