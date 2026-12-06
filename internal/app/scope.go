package app

import (
	"context"
	"errors"
	"log/slog"
	"slices"
	"strings"

	"github.com/philipsahli/fullharness/internal/classify"
	"github.com/philipsahli/fullharness/internal/scopecheck"
	"github.com/philipsahli/fullharness/internal/session"
	"github.com/philipsahli/fullharness/internal/starter"
	"github.com/philipsahli/fullharness/internal/tracker"
)

// scopes runs the Scope check on the typed-message path (#574, ADR 0028):
// a message the user types into a Session with a Purpose is checked before
// it is sent or queued, and one the check calls out is held back as the
// Session's refused message. Only POST /api/sessions/{id}/prompt comes
// here: a Session's first prompt, a skill button's prompt and every prompt
// fh builds (Autopilot, Fix with the Agent) take other paths and are never
// checked.
type scopes struct {
	// checker is nil while scope_check is off or config.toml has no
	// [classifier]: then nothing is checked and no classifier call is made.
	checker  *scopecheck.Checker
	sessions *session.Manager
	// classifier widens the Purpose after Do it here, in background; nil
	// without a [classifier] table (purposeClassifier).
	classifier *classify.Classifier
	background func(func(context.Context))
	// board reads a Project's board for a Session with a Feature. On GitHub
	// it is the cached gh read of up to ghCacheFor, so a message costs no
	// gh call of its own; local markdown is read fresh.
	board func(repo string) (tracker.Board, bool)
	// start starts the Session for Start as new Session.
	start *starter.Starter
	log   *slog.Logger
}

// scopeChecker is the Scope check config.toml asks for: nil unless
// scope_check is true and config.toml has a [classifier] table. The key
// alone does not turn the check on, so it never falls back to the default
// claude -p (#572, #581).
func scopeChecker(cfg config, c *classify.Classifier) *scopecheck.Checker {
	if !cfg.ScopeCheck || !cfg.Classifier.set {
		return nil
	}
	return scopecheck.New(c)
}

// send checks text for Session id and sends it, or queues it while a turn
// runs, or holds it back. refused is set when it was held back.
func (sc *scopes) send(ctx context.Context, id, text string) (refused *session.Refused, err error) {
	if sc.checker != nil {
		det, err := sc.sessions.Get(id)
		if err != nil {
			return nil, err
		}
		// An Exited Session takes no message; Prompt says so without a call.
		if det.State != session.Exited {
			r := sc.checker.Check(ctx, scopecheck.Input{Session: id, Scope: scopeText(det.Summary, sc.board),
				Message: text, LastAgentMessage: lastAgentMessage(det.Transcript)})
			if r.Err != nil {
				sc.log.Info("scope check did not decide, message sent", "session", id, "err", r.Err)
			}
			if !r.Send() {
				ref := session.Refused{ID: r.ID, Text: text, Reason: r.Reason}
				return &ref, sc.sessions.Refuse(id, ref)
			}
		}
	}
	return nil, sc.sessions.Prompt(id, text)
}

// scopeText is what the Scope check reads as Session sum's scope: its
// Feature's scope or its Purpose line (featureScope), then what Do it here
// added to a Feature's scope, after "Also: " (#575). An empty scope means
// no check (a Session with no Purpose).
func scopeText(sum session.Summary, board func(repo string) (tracker.Board, bool)) string {
	scope := featureScope(sum, board)
	if sum.PurposeAddition != "" {
		scope += "\nAlso: " + sum.PurposeAddition
	}
	return scope
}

// featureScope is, for a Session with a Feature (started from a Ticket or
// a Spec, or attached by the user), the Feature's Spec title and the
// titles of all its Tickets, open and closed, so rework, a review fix or
// another Ticket of the same Feature reads as in (#578). board reads the
// Feature at each check, so a Ticket added later counts. When the board
// can't be read or lacks the Feature, and for every other Session, it is
// the Purpose line.
func featureScope(sum session.Summary, board func(repo string) (tracker.Board, bool)) string {
	if sum.Link == nil {
		return sum.Purpose
	}
	b, ok := board(sum.Project)
	if !ok {
		return sum.Purpose
	}
	i := slices.IndexFunc(b.Features, func(f tracker.Feature) bool { return f.ID == sum.Link.Feature })
	if i < 0 {
		return sum.Purpose
	}
	f := b.Features[i]
	var s strings.Builder
	s.WriteString("Spec: " + f.Title)
	for _, t := range f.Tickets {
		s.WriteString("\nTicket #" + t.Number + ": " + t.Title)
		if t.Closed {
			s.WriteString(" (closed)")
		}
	}
	return s.String()
}

// lastAgentMessage is the context the Scope check gets, so a reply to the
// Agent's question reads as in (#579): the last text the Agent wrote in its
// last turn, that is after the last user message. Tool output sits in tool
// items and is not part of it. A last turn without text gives none: an
// earlier question was already answered by the message that started it.
// scopecheck cuts the text to its size cap. After a restart the transcript
// is what the Agent replayed on reopen, or empty.
func lastAgentMessage(items []session.Item) string {
	for i := len(items) - 1; i >= 0 && items[i].Type != "user"; i-- {
		if items[i].Type == "agent" {
			return items[i].Text
		}
	}
	return ""
}

// RefusedAction is a button on a refused message.
type RefusedAction string

const (
	// RefusedDoItHere sends the message as typed, or queues it.
	RefusedDoItHere RefusedAction = "do-it-here"
	// RefusedDismiss drops the refused message; its text goes back to the
	// composer of the tab that clicked.
	RefusedDismiss RefusedAction = "dismiss"
	// RefusedStartNewSession starts a Loose Session with the message as its
	// first prompt (#576); the old Session's Agent never gets it.
	RefusedStartNewSession RefusedAction = "start-new-session"
)

var errRefusedAction = errors.New(`send {"id": "<the refused message's id>", "action": "do-it-here" | "dismiss" | "start-new-session"}`)

// act does what the user clicked on Session id's refused message refusedID
// and records the click against the check. text is the message's text;
// started is the new Session for Start as new Session. withContext asks the
// old Session for a handoff note first (#577); act returns once the new
// Session started. When sending or starting fails, the refused message
// stays, so no text is lost.
func (sc *scopes) act(id, refusedID string, action RefusedAction, withContext bool) (text string, started *session.Summary, err error) {
	if action != RefusedDoItHere && action != RefusedDismiss && action != RefusedStartNewSession {
		return "", nil, errRefusedAction
	}
	var r session.Refused
	var note handoff
	if action == RefusedStartNewSession && withContext {
		if r, err = sc.sessions.HoldRefused(id, refusedID); err != nil {
			return "", nil, err
		}
		note = sc.handoffNote(id)
		sc.sessions.TakeHeldRefused(id, refusedID)
	} else if r, err = sc.sessions.TakeRefused(id, refusedID); err != nil {
		return "", nil, err
	}
	button := scopecheck.Dismiss
	switch action {
	case RefusedDoItHere:
		if err := sc.sessions.Prompt(id, r.Text); err != nil {
			// The Agent is gone.
			_ = sc.sessions.Refuse(id, r) // fails only for a Session closed meanwhile
			return "", nil, err
		}
		button = scopecheck.DoItHere
		sc.widen(id, r.Text)
	case RefusedStartNewSession:
		sum, err := sc.startNew(id, r, note)
		if err != nil {
			_ = sc.sessions.Refuse(id, r) // fails only for a Session closed meanwhile
			return "", nil, err
		}
		started, button = &sum, scopecheck.StartNewSession
	}
	if sc.checker != nil {
		if err := sc.checker.Clicked(r.ID, button); err != nil {
			sc.log.Error("record refused-message button failed", "session", id, "err", err)
		}
	}
	return r.Text, started, nil
}

// startNew starts the Session for Start as new Session: in Session id's
// Project, with its Agent, and refused message r as its first prompt, after
// note's text when there is one.
func (sc *scopes) startNew(id string, r session.Refused, note handoff) (session.Summary, error) {
	det, err := sc.sessions.Get(id)
	if err != nil {
		return session.Summary{}, err
	}
	return sc.start.StartLoose(det.Project, det.Agent, starter.Loose{Message: r.Text, Note: note.text, Notice: note.missing})
}

// HandoffNotePrompt is the fixed prompt of the note turn (#577): fh sends
// it to the old Session for Start as new Session with context. It names no
// message, so it stays the same for every Session.
const HandoffNotePrompt = "The user moves a piece of work out of this Session into a new Session, " +
	"because it is outside this Session's Purpose. Write a short note for the Agent of the new Session: " +
	"what it needs to know from this Session, such as decisions, file names, conventions and open questions. " +
	"Answer with the note only, in a few lines, and change no files."

// handoff is the old Session's handoff note: its text, or why it is
// missing.
type handoff struct {
	text    string
	missing string // the notice for the new Session; empty when there is a note
}

// handoffNote runs the note turn on Session id and waits for its end. The
// turn goes through Ask, not the typed path, so the Scope check never sees
// it.
func (sc *scopes) handoffNote(id string) handoff {
	text, err := sc.sessions.Ask(id, HandoffNotePrompt)
	text = strings.TrimSpace(text)
	switch {
	case err != nil:
		sc.log.Info("handoff note missing", "session", id, "err", err)
		return handoff{missing: "No handoff note: the old Session's note turn did not finish (" + err.Error() +
			"). This Session started with your message alone."}
	case text == "":
		return handoff{missing: "No handoff note: the old Session's Agent wrote none. This Session started with your message alone."}
	}
	return handoff{text: text}
}

// widen widens Session id's Purpose to cover text, which Do it here just
// sent (#575). It runs in the background, so the message never waits for
// it; a failed call leaves the Purpose as it was. A Session with a
// Feature widens its PurposeAddition instead (session.WidenPurpose).
func (sc *scopes) widen(id, text string) {
	if sc.classifier == nil {
		return
	}
	det, err := sc.sessions.Get(id)
	if err != nil {
		return
	}
	from := det.Purpose
	if det.Link != nil {
		from = det.PurposeAddition
	}
	sc.background(func(ctx context.Context) {
		line, err := widenPurpose(ctx, sc.classifier, id, from, text)
		if err != nil {
			sc.log.Info("Purpose not widened", "session", id, "err", err)
			return
		}
		_ = sc.sessions.WidenPurpose(id, from, line) // fails only for a Session closed meanwhile
	})
}
