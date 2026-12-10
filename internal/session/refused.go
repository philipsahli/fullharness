package session

import "errors"

// Refused is a message the user typed that the Scope check called outside
// the Session's Purpose (#574). fh did not send it; it stays on the Session
// until the user picks what happens to it. Like the Queued message it lives
// as long as fh runs, not across a restart.
type Refused struct {
	// ID names the Scope check that refused it: the classifier call's ID,
	// so the button the user picks is recorded against that call.
	ID     string `json:"id"`
	Text   string `json:"text"`   // the message as the user typed it
	Reason string `json:"reason"` // the check's one-line reason
	// WritingNote is set while fh waits for the old Session's handoff note
	// for Start as new Session with context (#577); no button acts on it
	// meanwhile.
	WritingNote bool `json:"writingNote,omitempty"`
}

var (
	// ErrNoRefused: the Session has no refused message with that ID; another
	// tab picked a button for it first, or a newer one replaced it.
	ErrNoRefused = errors.New("this Session has no such refused message")
	// ErrWritingNote: a button was clicked while fh waits for the handoff
	// note of that refused message.
	ErrWritingNote = errors.New("fh is waiting for the handoff note of this message")
	// ErrNoteBusy: a message was held back while fh writes the handoff note
	// of the one held back before (#577). It is not kept, so the tab keeps
	// it in the composer.
	ErrNoteBusy = errors.New("not sent: outside this Session's Purpose, and fh is still writing the handoff note " +
		"for the message held back before. Send it again once the new Session has started")
)

// Refuse keeps r as Session id's refused message. A Session holds one: the
// text of one it replaces goes back to the composer as Unsent, so no typed
// text is lost. One that waits for its note (HoldRefused) is not replaced:
// it goes to the new Session, and the wait stays on screen; r is refused
// with ErrNoteBusy.
func (m *Manager) Refuse(id string, r Refused) error {
	s, err := m.find(id)
	if err != nil {
		return err
	}
	s.mu.Lock()
	old := s.sum.Refused
	if old != nil && old.WritingNote {
		s.mu.Unlock()
		return ErrNoteBusy
	}
	if old != nil {
		s.sum.Unsent = joinMessages(s.sum.Unsent, old.Text)
	}
	s.sum.Refused = &r
	s.mu.Unlock()
	s.publish()
	return nil
}

// TakeRefused removes Session id's refused message refusedID and returns
// it, for the button the user picked. Checked and cleared under one lock,
// so of two tabs that click at once only one gets it. It refuses one that
// waits for its note with ErrWritingNote.
func (m *Manager) TakeRefused(id, refusedID string) (Refused, error) {
	return m.takeRefused(id, refusedID, false)
}

// HoldRefused marks Session id's refused message refusedID as waiting for
// its handoff note and returns it, for Start as new Session with context.
// Every tab shows the wait, and TakeRefused refuses it until
// TakeHeldRefused takes it.
func (m *Manager) HoldRefused(id, refusedID string) (Refused, error) {
	s, err := m.find(id)
	if err != nil {
		return Refused{}, err
	}
	s.mu.Lock()
	r := s.sum.Refused
	switch {
	case r == nil || r.ID != refusedID:
		s.mu.Unlock()
		return Refused{}, ErrNoRefused
	case r.WritingNote:
		s.mu.Unlock()
		return Refused{}, ErrWritingNote
	}
	held := *r
	held.WritingNote = true
	s.sum.Refused = &held
	s.mu.Unlock()
	s.publish()
	return *r, nil
}

// TakeHeldRefused removes the refused message HoldRefused held, once the
// note is written. Refuse does not replace a held message, so it is there
// unless the Session is gone.
func (m *Manager) TakeHeldRefused(id, refusedID string) {
	_, _ = m.takeRefused(id, refusedID, true) // the Session is gone: nothing to take
}

func (m *Manager) takeRefused(id, refusedID string, held bool) (Refused, error) {
	s, err := m.find(id)
	if err != nil {
		return Refused{}, err
	}
	s.mu.Lock()
	r := s.sum.Refused
	switch {
	case r == nil || r.ID != refusedID:
		s.mu.Unlock()
		return Refused{}, ErrNoRefused
	case r.WritingNote != held:
		s.mu.Unlock()
		return Refused{}, ErrWritingNote
	}
	s.sum.Refused = nil
	s.mu.Unlock()
	s.publish()
	return *r, nil
}
