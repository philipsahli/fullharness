package session

import (
	"errors"
	"strings"
	"unicode/utf8"
)

// Where a Session's Purpose comes from (Summary.PurposeSource). An empty
// source goes with an empty Purpose.
const (
	// PurposeUser: the user typed it in the Session header. No other source
	// replaces it.
	PurposeUser = "user"
	// PurposeTicket and PurposeFeature: the title of the Ticket or the
	// Feature the Session is linked to, as the Issue tracker last had it.
	PurposeTicket  = "ticket"
	PurposeFeature = "feature"
	// PurposeIdea: the name of the Idea a Grill new idea Session is for.
	PurposeIdea = "idea"
	// PurposeDerived: one line the classifier command derived from the
	// first message the user sent (#573). Every other source replaces it.
	PurposeDerived = "derived"
	// PurposeWidened: the line the classifier command derived from the old
	// Purpose and a refused message the user sent with Do it here (#575).
	// The user's next edit replaces it.
	PurposeWidened = "widened"
)

// MaxPurpose is how many characters a Purpose the user types may have: it
// is one line in the Session header and in a rail row.
const MaxPurpose = 200

// ErrPurposeLong: the user's Purpose has more than MaxPurpose characters.
var ErrPurposeLong = errors.New("a Purpose is one line of at most 200 characters")

// SetPurpose saves the Purpose the user typed for Session id. It is one
// line: line breaks and runs of spaces become one space. An empty text
// takes the user's edit back, so the Purpose comes again from the Idea, or
// from the Ticket or Feature on the next read of the Issue tracker.
func (m *Manager) SetPurpose(id, text string) error {
	s, err := m.find(id)
	if err != nil {
		return err
	}
	text = strings.Join(strings.Fields(text), " ")
	if utf8.RuneCountInString(text) > MaxPurpose {
		return ErrPurposeLong
	}
	s.change(func(sum *Summary) {
		switch {
		case text != "":
			sum.Purpose, sum.PurposeSource = text, PurposeUser
		case s.idea.Name != "":
			sum.Purpose, sum.PurposeSource = s.idea.Name, PurposeIdea
		default:
			sum.Purpose, sum.PurposeSource = "", ""
		}
	})
	m.persist()
	return nil
}

// DerivedPurpose sets Session id's Purpose to text, with PurposeDerived,
// unless it has a Purpose already: the derived line arrives seconds after
// the Session started, and a Purpose the user typed or one from the Issue
// tracker in the meantime ranks above it.
func (m *Manager) DerivedPurpose(id, text string) error {
	s, err := m.find(id)
	if err != nil {
		return err
	}
	s.mu.Lock()
	if s.sum.PurposeSource != "" || text == "" {
		s.mu.Unlock()
		return nil
	}
	s.sum.Purpose, s.sum.PurposeSource = text, PurposeDerived
	s.mu.Unlock()
	s.publish()
	m.persist()
	return nil
}

// WidenPurpose saves line, which the classifier command derived from
// from and a message the user sent with Do it here (#575). A Session with
// a Feature keeps the Feature as its scope: line becomes its
// PurposeAddition. Any other Session gets line as its Purpose. from is the
// Purpose, or the addition, the line was derived from; when it changed
// while the classifier ran, the user edited it, and the edit stays.
func (m *Manager) WidenPurpose(id, from, line string) error {
	s, err := m.find(id)
	if err != nil {
		return err
	}
	s.mu.Lock()
	field := &s.sum.Purpose
	if s.sum.Link != nil {
		field = &s.sum.PurposeAddition
	}
	if *field != from || line == "" {
		s.mu.Unlock()
		return nil
	}
	*field = line
	if s.sum.Link == nil {
		s.sum.PurposeSource = PurposeWidened
	}
	s.mu.Unlock()
	s.publish()
	m.persist()
	return nil
}

// ErrNoAddition: only a Session with a Feature has a PurposeAddition; any
// other Session's Purpose is edited whole.
var ErrNoAddition = errors.New("only a Session with a Feature has an addition to its Purpose; edit the Purpose")

// SetPurposeAddition saves the user's edit of Session id's
// PurposeAddition, as one line like SetPurpose. An empty text removes it.
func (m *Manager) SetPurposeAddition(id, text string) error {
	s, err := m.find(id)
	if err != nil {
		return err
	}
	text = strings.Join(strings.Fields(text), " ")
	if utf8.RuneCountInString(text) > MaxPurpose {
		return ErrPurposeLong
	}
	s.mu.Lock()
	if s.sum.Link == nil {
		s.mu.Unlock()
		return ErrNoAddition
	}
	s.sum.PurposeAddition = text
	s.mu.Unlock()
	s.publish()
	m.persist()
	return nil
}

// PurposeFromTracker sets Session id's Purpose to text, which the caller
// read from the Issue tracker for the Session's link; source is
// PurposeTicket or PurposeFeature. A Purpose the user typed stays.
func (m *Manager) PurposeFromTracker(id, text, source string) error {
	s, err := m.find(id)
	if err != nil {
		return err
	}
	s.mu.Lock()
	same := s.sum.Purpose == text && s.sum.PurposeSource == source
	if s.sum.PurposeSource == PurposeUser || same || text == "" {
		s.mu.Unlock()
		return nil
	}
	s.sum.Purpose, s.sum.PurposeSource = text, source
	s.mu.Unlock()
	s.publish()
	m.persist()
	return nil
}
