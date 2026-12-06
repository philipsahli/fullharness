package app

import (
	"context"
	"log/slog"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/philipsahli/fullharness/internal/classify"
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

// purposes derives the Purpose of a Session that has none from the first
// message the user sends it: its starting prompt, or the first one sent
// from the composer. The call runs in the background, so no turn waits for
// it, and a failed call leaves the Session without a Purpose.
type purposes struct {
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
// call: any of those gives the Session its Purpose instead.
func (p *purposes) sent(sum session.Summary, text string) {
	if strings.TrimSpace(text) == "" || sum.Link != nil || sum.Idea != "" || sum.PurposeSource != "" {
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
