package session

import "errors"

// FromFh marks a user item whose prompt fh sent on its own (Item.From).
const FromFh = "fh"

// ErrTurnCancelled: the turn fh asked for was cancelled.
var ErrTurnCancelled = errors.New("the turn was cancelled")

// ask is one turn fh asked for: its prompt, and where the Agent's answer
// goes once the turn ends.
type ask struct {
	text string
	done chan askReply // buffered, so answering never blocks
}

type askReply struct {
	text string
	err  error
}

// answer sends a's reply; a is nil for a turn nobody asked fh for.
func (a *ask) answer(text string, err error) {
	if a != nil {
		a.done <- askReply{text, err}
	}
}

// Ask runs text as one turn of Session id that fh sends on its own, such as
// the handoff note's (#577), and returns the text of the turn's last Agent
// message. The conversation shows the prompt as sent by fh. While a turn
// runs, or the Agent is starting, it waits for that turn to end, and goes
// before the Queued message. It returns ErrTurnCancelled for a cancelled
// turn, the Agent's error for a failed one, and ErrNotRunning when the
// Agent exits first.
func (m *Manager) Ask(id, text string) (string, error) {
	s, err := m.find(id)
	if err != nil {
		return "", err
	}
	a := &ask{text: text, done: make(chan askReply, 1)}
	started, err := s.beginAsk(a)
	if err != nil {
		return "", err
	}
	if started {
		if !m.track() {
			return "", ErrNotRunning // fh is quitting
		}
		go func() {
			defer m.work.Done()
			s.prompt(a.text, a)
		}()
	}
	r := <-a.done
	return r.text, r.err
}

// beginAsk starts a's turn now and reports true when the Session is
// between turns, or puts a after the running turn, as beginTurnOrQueue
// does for a typed message.
func (s *session) beginAsk(a *ask) (bool, error) {
	s.mu.Lock()
	state := s.sum.State
	if state == Waiting && s.sum.Waiting == WaitingTurn {
		state = Idle
	}
	switch state {
	case Exited:
		s.mu.Unlock()
		return false, ErrNotRunning
	case Idle:
		s.startTurnLocked()
		s.deriveLocked()
		s.mu.Unlock()
		s.publish()
		return true, nil
	default:
		s.asks = append(s.asks, a)
		s.mu.Unlock()
		return false, nil
	}
}

// nextAskLocked takes the first waiting ask, or nil; the caller holds s.mu.
func (s *session) nextAskLocked() *ask {
	if len(s.asks) == 0 {
		return nil
	}
	a := s.asks[0]
	s.asks = s.asks[1:]
	return a
}

// dropAsksLocked answers every waiting ask with ErrNotRunning, for an
// Agent that exited; the caller holds s.mu.
func (s *session) dropAsksLocked() {
	for _, a := range s.asks {
		a.answer("", ErrNotRunning)
	}
	s.asks = nil
}

// lastAgentTextLocked is the text of the last Agent message at or after
// transcript index from; the caller holds s.mu.
func (s *session) lastAgentTextLocked(from int) string {
	for i := len(s.transcript) - 1; i >= from && i >= 0; i-- {
		if s.transcript[i].Type == "agent" {
			return s.transcript[i].Text
		}
	}
	return ""
}
