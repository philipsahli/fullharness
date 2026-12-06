package app

import (
	"context"
	"errors"
	"log/slog"

	"github.com/philipsahli/fullharness/internal/classify"
	"github.com/philipsahli/fullharness/internal/scopecheck"
	"github.com/philipsahli/fullharness/internal/session"
	"github.com/philipsahli/fullharness/internal/starter"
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
	// classifier widens the Purpose after Do it here, in background.
	classifier *classify.Classifier
	background func(func(context.Context))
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
			r := sc.checker.Check(ctx, scopecheck.Input{Session: id, Scope: scopeText(det.Summary),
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
// Purpose line. An empty one means no check (a Session with no Purpose).
// What Do it here added to a Feature's scope follows it (#575).
func scopeText(sum session.Summary) string {
	scope := sum.Purpose
	if sum.PurposeAddition != "" {
		scope += "\nAlso: " + sum.PurposeAddition
	}
	return scope
}

// lastAgentMessage is the context the Scope check gets: the text of the
// conversation's last Agent message, so a reply to it reads as in.
func lastAgentMessage(items []session.Item) string {
	for i := len(items) - 1; i >= 0; i-- {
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
// started is the new Session for Start as new Session. When sending or
// starting fails, the refused message stays, so no text is lost.
func (sc *scopes) act(id, refusedID string, action RefusedAction) (text string, started *session.Summary, err error) {
	if action != RefusedDoItHere && action != RefusedDismiss && action != RefusedStartNewSession {
		return "", nil, errRefusedAction
	}
	r, err := sc.sessions.TakeRefused(id, refusedID)
	if err != nil {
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
		sum, err := sc.startNew(id, r)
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
// Project, with its Agent, and refused message r as its first prompt.
func (sc *scopes) startNew(id string, r session.Refused) (session.Summary, error) {
	det, err := sc.sessions.Get(id)
	if err != nil {
		return session.Summary{}, err
	}
	return sc.start.StartLoose(det.Project, det.Agent, r.Text)
}

// widen widens Session id's Purpose to cover text, which Do it here just
// sent (#575). It runs in the background, so the message never waits for
// it; a failed call leaves the Purpose as it was. A Session with a
// Feature widens its PurposeAddition instead (session.WidenPurpose).
func (sc *scopes) widen(id, text string) {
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
