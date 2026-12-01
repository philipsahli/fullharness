//go:build darwin && app

package desktop

import (
	"os"
	"path/filepath"
	"sync/atomic"

	"github.com/wailsapp/wails/v3/pkg/application"

	"github.com/philipsahli/fullharness/internal/clilink"
)

// windowShower is the server's way to bring the window to the front when a
// second fh launch asks for it (app.Options.ShowWindow). The server has to
// get it before it starts, and the window exists only after: until set, show
// does nothing, and by then the window is about to appear anyway.
type windowShower struct {
	f atomic.Pointer[func()]
}

func (s *windowShower) set(f func()) { s.f.Store(&f) }

func (s *windowShower) show() {
	if f := s.f.Load(); f != nil {
		(*f)()
	}
}

// installCLI runs the menu item "Install command-line tool": it links this
// binary into ~/.local/bin and says in a dialog what it did, or why it could
// not. Users of the DMG get the fh command this way; Homebrew links it
// itself (ADR 0011).
func installCLI(wails *application.App) {
	res, err := linkSelf()
	if err != nil {
		wails.Dialog.Error().SetTitle("Could not install the command-line tool").SetMessage(err.Error()).Show()
		return
	}
	wails.Dialog.Info().SetTitle("Command-line tool installed").SetMessage(res.Message()).Show()
}

func linkSelf() (clilink.Result, error) {
	exe, err := os.Executable()
	if err != nil {
		return clilink.Result{}, err
	}
	// fh itself may have been started through an older link; the new link
	// has to point at the binary in the bundle, not at that link.
	if exe, err = filepath.EvalSymlinks(exe); err != nil {
		return clilink.Result{}, err
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return clilink.Result{}, err
	}
	// PATH is the login shell's by now (useLoginShellPath), so the answer to
	// "is the folder on PATH" is the one the user's terminal would give.
	return clilink.Install(exe, filepath.Join(home, ".local", "bin"), os.Getenv("PATH"))
}
