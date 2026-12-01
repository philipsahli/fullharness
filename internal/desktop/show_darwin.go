//go:build darwin && app

package desktop

import "sync/atomic"

// windowShower is the server's way to bring the window to the front when a
// second fh launch asks for it (app.Options.ShowWindow). The server has to
// get it before it starts, and the window exists only after: until set, show
// does nothing, and by then the window is about to appear anyway.
type windowShower struct {
	fn atomic.Pointer[func()]
}

func (s *windowShower) set(f func()) { s.fn.Store(&f) }

func (s *windowShower) show() {
	if f := s.fn.Load(); f != nil {
		(*f)()
	}
}
