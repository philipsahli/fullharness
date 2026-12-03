package app

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"runtime/debug"
)

// KeepCrashes makes the Go runtime write the stack of a crash to
// <dir>/crash.log (mode 0600) as well as to stderr, which nobody sees when
// fh.app was started from Finder or the Dock (#479). It applies to the whole
// process, so cmd/fh calls it once, before Start.
//
// If the run before this one crashed, its crash.log is kept as
// crash.prev.log, in place of an older one, and that path is returned for
// Options.PreviousCrash. Only the last crash is kept.
func KeepCrashes(dir string) (previous string, err error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	path := filepath.Join(dir, "crash.log")
	info, err := os.Stat(path)
	switch {
	case errors.Is(err, fs.ErrNotExist):
	case err != nil:
		return "", err
	case info.Size() > 0:
		previous = filepath.Join(dir, "crash.prev.log")
		if err := os.Rename(path, previous); err != nil {
			return "", err
		}
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return previous, err
	}
	// The runtime keeps its own copy of the file, so this one can go.
	defer func() { _ = f.Close() }() // nothing was written through it
	return previous, debug.SetCrashOutput(f, debug.CrashOptions{})
}
