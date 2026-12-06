package app

import (
	"github.com/philipsahli/fullharness/internal/session"
	"github.com/philipsahli/fullharness/internal/tracker"
)

// linkPurpose is the Purpose of a Session with link l, read from board:
// "Ticket #N: <title>" for a Ticket's Session, the Feature's title for a
// Session about the whole Feature (Spec #510). Both are empty when board
// doesn't have the Feature or the Ticket.
func linkPurpose(board tracker.Board, l tracker.Link) (text, source string) {
	for _, f := range board.Features {
		if f.ID != l.Feature {
			continue
		}
		if l.Ticket == "" {
			return f.Title, session.PurposeFeature
		}
		for _, t := range f.Tickets {
			if t.Number == l.Ticket {
				return ticketLine(t), session.PurposeTicket
			}
		}
	}
	return "", ""
}

// ticketLine names Ticket t as "Ticket #N: <title>", in a Ticket's
// Session's Purpose and in a Feature's scope (featureScope), so a Ticket
// reads the same in the header and in what the Scope check reads.
func ticketLine(t tracker.Ticket) string {
	return "Ticket #" + t.Number + ": " + t.Title
}

// startPurpose is linkPurpose for a Session about to start in repo
// (starter.Starter.Purpose). It reads the board the way a new Idea reads
// its known Specs: from the cached gh read when that is young enough.
func (b *boards) startPurpose(repo string, l tracker.Link) (text, source string) {
	board, ok := b.read(repo, false)
	if !ok {
		return "", ""
	}
	return linkPurpose(board, l)
}

// followTracker brings the Purpose of each linked Session of project in
// line with board, which was just read: a Ticket whose title changed, a
// Session started while the tracker couldn't be read, an Idea linked to its
// Spec. session.Manager keeps a Purpose the user typed.
func followTracker(project string, board tracker.Board, sessions *session.Manager) {
	for _, s := range sessions.List() {
		if s.Project != project || s.Link == nil {
			continue
		}
		if text, source := linkPurpose(board, *s.Link); text != "" {
			_ = sessions.PurposeFromTracker(s.ID, text, source) // fails only for a Session closed meanwhile
		}
	}
}
