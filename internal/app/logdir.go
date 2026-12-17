package app

import (
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

// DefaultLogDir is the folder for fh.log, crash.log and the Session logs
// when no --dir is given: the one the OS keeps logs in, so Console.app on
// macOS lists them (#481). Config and state stay in DefaultDir.
func DefaultLogDir() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return logDirFor(runtime.GOOS, home, os.Getenv), nil
}

// sessionLogs is the subfolder of the log folder that holds one log per
// Session, <session-id>.log, with what its Agent wrote to stderr.
const sessionLogs = "logs"

// movedLogs are the files an fh before #481 kept in the config folder,
// besides the Session logs. fh.log comes last: MoveLogs runs only while
// the log folder has no fh.log, so a move cut short is finished at the
// next start.
var movedLogs = []string{"watch-start.log", "crash.prev.log", "crash.log", "fh.log"}

// MoveLogs moves the logs an fh before #481 wrote to configDir into
// logDir, once: when logDir has no fh.log and configDir has one. It makes
// logDir (mode 0700) if it is missing. cmd/fh calls it before KeepCrashes
// and Start, never with --dir.
//
// It returns the folder fh logs to in this run: logDir, or configDir when
// logDir can't be made or a file failed to move, with the error. Logging
// to configDir then keeps logDir without an fh.log, so the next start
// tries the move again, and a Session that is reopened finds its log.
//
// A Session log keeps its name and its modification time, so a Session
// that is reopened appends to the same file and the 7-day sweep (#480)
// ages it as before. On Unix an fh that still runs keeps writing to the
// files it has open, now in logDir.
func MoveLogs(configDir, logDir string) (string, error) {
	if err := os.MkdirAll(logDir, 0o700); err != nil {
		return configDir, err
	}
	if exists(filepath.Join(logDir, "fh.log")) || !exists(filepath.Join(configDir, "fh.log")) {
		return logDir, nil
	}
	if err := moveLogs(configDir, logDir); err != nil {
		return configDir, err
	}
	return logDir, nil
}

func moveLogs(configDir, logDir string) error {
	oldSessions := filepath.Join(configDir, sessionLogs)
	entries, err := os.ReadDir(oldSessions)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	if len(entries) > 0 {
		if err := os.MkdirAll(filepath.Join(logDir, sessionLogs), 0o700); err != nil {
			return err
		}
	}
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".log") {
			continue
		}
		if err := moveFile(filepath.Join(oldSessions, e.Name()), filepath.Join(logDir, sessionLogs, e.Name())); err != nil {
			return err
		}
	}
	_ = os.Remove(oldSessions) // only when empty; anything else left there stays
	for _, name := range movedLogs {
		err := moveFile(filepath.Join(configDir, name), filepath.Join(logDir, name))
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
	}
	return nil
}

// moveFile renames from to to. A rename can't cross volumes, for example
// when ~/.config links to another disk, so on failure it copies the file
// and its modification time, then deletes from.
func moveFile(from, to string) error {
	err := os.Rename(from, to)
	var link *os.LinkError
	if err == nil || !errors.As(err, &link) || errors.Is(err, fs.ErrNotExist) {
		return err
	}
	if copyFile(from, to) != nil {
		return err // the rename's error says what went wrong first
	}
	return os.Remove(from)
}

// copyFile copies from to a new file to. A part copy is deleted; from
// stays whole.
func copyFile(from, to string) error {
	src, err := os.Open(from)
	if err != nil {
		return err
	}
	defer func() { _ = src.Close() }() // read only
	info, err := src.Stat()
	if err != nil {
		return err
	}
	dst, err := os.OpenFile(to, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	_, err = io.Copy(dst, src)
	if cerr := dst.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Chtimes(to, info.ModTime(), info.ModTime())
	}
	if err != nil {
		_ = os.Remove(to) // fh made it above; the copy error is the one worth reporting
	}
	return err
}

func exists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

// logDirFor takes the OS, home folder and environment as arguments so one
// test covers every OS.
func logDirFor(goos, home string, getenv func(string) string) string {
	switch goos {
	case "darwin":
		return filepath.Join(home, "Library", "Logs", "fullharness")
	case "windows":
		local := getenv("LOCALAPPDATA")
		if local == "" {
			local = filepath.Join(home, "AppData", "Local")
		}
		return filepath.Join(local, "fullharness", "Logs")
	default:
		// The XDG Base Directory spec: a relative path is to be ignored.
		if state := getenv("XDG_STATE_HOME"); filepath.IsAbs(state) {
			return filepath.Join(state, "fullharness")
		}
		return filepath.Join(home, ".local", "state", "fullharness")
	}
}
