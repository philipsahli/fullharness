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
}

// ErrNoRefused: the Session has no refused message with that ID; another
// tab picked a button for it first, or a newer one replaced it.
var ErrNoRefused = errors.New("this Session has no such refused message")

// Refuse keeps r as Session id's refused message. A Session holds one: the
// text of one it replaces goes back to the composer as Unsent, so no typed
// text is lost.
func (m *Manager) Refuse(id string, r Refused) error {
	s, err := m.find(id)
	if err != nil {
		return err
	}
	s.change(func(sum *Summary) {
		if old := sum.Refused; old != nil {
			sum.Unsent = joinMessages(sum.Unsent, old.Text)
		}
		sum.Refused = &r
	})
	return nil
}

// TakeRefused removes Session id's refused message refusedID and returns
// it, for the button the user picked. Checked and cleared under one lock,
// so of two tabs that click at once only one gets it.
func (m *Manager) TakeRefused(id, refusedID string) (Refused, error) {
	s, err := m.find(id)
	if err != nil {
		return Refused{}, err
	}
	s.mu.Lock()
	r := s.sum.Refused
	if r == nil || r.ID != refusedID {
		s.mu.Unlock()
		return Refused{}, ErrNoRefused
	}
	s.sum.Refused = nil
	s.mu.Unlock()
	s.publish()
	return *r, nil
}
