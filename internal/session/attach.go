package session

import (
	"errors"

	"github.com/philipsahli/fullharness/internal/tracker"
)

// Errors of Attach and Detach.
var (
	ErrHasFeature  = errors.New("this Session already belongs to a Feature")
	ErrIsIdea      = errors.New("this Session is an Idea; link it to its Spec on the board")
	ErrNotAttached = errors.New("this Session is Loose; there is nothing to detach")
	ErrStartedFrom = errors.New("this Session was started from its Feature and keeps it; only a Session you attached can be detached")
)

// Attach puts Loose Session id into feature, a Feature of its Project that
// the caller has checked: the Session's link names the Feature, marked as
// set by the user. Its Worktree and branch stay as they are. An Idea's
// Session is not Loose: the board links it to its Spec (LinkSpec).
func (m *Manager) Attach(id, feature string) error {
	s, err := m.find(id)
	if err != nil {
		return err
	}
	s.mu.Lock()
	switch {
	case s.sum.Link != nil:
		s.mu.Unlock()
		return ErrHasFeature
	case s.idea.Name != "":
		s.mu.Unlock()
		return ErrIsIdea
	}
	s.sum.Link = &tracker.Link{Feature: feature, Attached: true}
	s.mu.Unlock()
	m.cfg.Log.Info("session attached", "session", id, "feature", feature)
	m.persist()
	s.publish()
	return nil
}

// Detach makes a Session the user attached Loose again. A Session started
// from a Ticket or a Spec, and an Idea linked to its Spec, keep their link.
// A Purpose taken from the Feature goes with the link, so the Loose row is
// not named after a Feature the Session left; one the user typed stays.
// A Loose Session has no PurposeAddition (#578): one that Do it here added
// to the Feature's scope becomes the Purpose when none is left, and is
// dropped beside the user's Purpose, which already says what the Session is
// for.
func (m *Manager) Detach(id string) error {
	s, err := m.find(id)
	if err != nil {
		return err
	}
	s.mu.Lock()
	switch {
	case s.sum.Link == nil:
		s.mu.Unlock()
		return ErrNotAttached
	case !s.sum.Link.Attached:
		s.mu.Unlock()
		return ErrStartedFrom
	}
	feature := s.sum.Link.Feature
	s.sum.Link = nil
	if src := s.sum.PurposeSource; src == PurposeFeature || src == PurposeTicket {
		s.sum.Purpose, s.sum.PurposeSource = "", ""
	}
	if s.sum.Purpose == "" && s.sum.PurposeAddition != "" {
		s.sum.Purpose, s.sum.PurposeSource = s.sum.PurposeAddition, PurposeWidened
	}
	s.sum.PurposeAddition = ""
	s.mu.Unlock()
	m.cfg.Log.Info("session detached", "session", id, "feature", feature)
	m.persist()
	s.publish()
	return nil
}
