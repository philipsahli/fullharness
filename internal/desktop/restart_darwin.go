//go:build darwin && app

package desktop

import (
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"syscall"
)

// restartApp is app.UpdateOptions.Restart (#391): Homebrew has put the new
// release where this app was started from, and this process still runs the
// old one. It leaves a helper behind that opens the app again once this
// process is gone, then quits without the Quit warning: the user saw what
// the update stops before they confirmed it. It returns at once.
//
// When the helper can't start, fh keeps running the old release and says
// why on stderr; quitting then would leave the user with no fh at all.
func restartApp(quit func()) {
	if err := openAgainAfterExit(); err != nil {
		fmt.Fprintln(os.Stderr, "fh: updated, but could not start again; quit and open fh:", err)
		return
	}
	quit()
}

// waitThenRun waits for the process $1 to end and then runs the rest of its
// arguments. Two fh can't run on one folder, and macOS only brings a running
// app to the front instead of starting it, so the new fh has to wait for
// this one.
const waitThenRun = `while kill -0 "$1" 2>/dev/null; do sleep 0.2; done; shift; exec "$@"`

// openAgainAfterExit starts the helper, with the arguments this launch got
// (--dir, --port), so the new fh serves the same folder.
func openAgainAfterExit() error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	args := []string{"-c", waitThenRun, "fh-restart", strconv.Itoa(os.Getpid())}
	if bundle, ok := bundleOf(exe); ok {
		// Through macOS, as a click in Finder would: the app then gets its
		// Dock icon and the login shell's PATH (useLoginShellPath).
		args = append(args, "/usr/bin/open", bundle, "--args")
	} else {
		args = append(args, exe) // a binary outside a bundle (go build -tags app)
	}
	cmd := exec.Command("/bin/sh", append(args, os.Args[1:]...)...)
	// Its own session, so it outlives this process and the terminal that
	// may have started it.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	return cmd.Start()
}

// bundleOf is the .app that holds the binary exe (…/fh.app/Contents/MacOS/fh).
func bundleOf(exe string) (string, bool) {
	i := strings.LastIndex(exe, ".app/Contents/MacOS/")
	if i < 0 {
		return "", false
	}
	return exe[:i+len(".app")], true
}
