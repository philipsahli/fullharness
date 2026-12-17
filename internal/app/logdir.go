package app

import (
	"errors"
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
var movedLogs = []string{"crash.prev.log", "crash.log", "fh.log"}

// MoveLogs moves the logs an fh before #481 wrote to configDir into
// logDir, once: when logDir has no fh.log and configDir has one. It makes
// logDir (mode 0700) in any case, and does nothing more when both are the
// same folder (--dir). cmd/fh calls it before KeepCrashes and Start.
//
// A Session log keeps its name and its modification time, so a Session
// that is reopened appends to the same file and the 7-day sweep (#480)
// ages it as before. On Unix an fh that still runs keeps writing to the
// files it has open, now in logDir.
//
// A file that fails to move stays where it was and the error is returned;
// the moves before it stand.
func MoveLogs(configDir, logDir string) error {
	if err := os.MkdirAll(logDir, 0o700); err != nil {
		return err
	}
	if filepath.Clean(configDir) == filepath.Clean(logDir) {
		return nil
	}
	if exists(filepath.Join(logDir, "fh.log")) || !exists(filepath.Join(configDir, "fh.log")) {
		return nil
	}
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
		if err := os.Rename(filepath.Join(oldSessions, e.Name()), filepath.Join(logDir, sessionLogs, e.Name())); err != nil {
			return err
		}
	}
	_ = os.Remove(oldSessions) // only when empty; anything else left there stays
	for _, name := range movedLogs {
		err := os.Rename(filepath.Join(configDir, name), filepath.Join(logDir, name))
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
	}
	return nil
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
