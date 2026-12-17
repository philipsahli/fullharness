package app_test

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/philipsahli/fullharness/internal/app"
)

func env(vars map[string]string) func(string) string {
	return func(k string) string { return vars[k] }
}

func TestTheLogFolderIsTheOnesOSKeepsLogsIn(t *testing.T) {
	t.Parallel()
	home := filepath.Join("/", "home", "ann")
	cases := []struct {
		name string
		goos string
		env  map[string]string
		want string
	}{
		{"macOS", "darwin", nil, filepath.Join(home, "Library", "Logs", "fullharness")},
		{"Windows", "windows", map[string]string{"LOCALAPPDATA": filepath.Join("/", "C", "Users", "ann", "AppData", "Local")},
			filepath.Join("/", "C", "Users", "ann", "AppData", "Local", "fullharness", "Logs")},
		{"Windows without LOCALAPPDATA", "windows", nil, filepath.Join(home, "AppData", "Local", "fullharness", "Logs")},
		{"Linux with XDG_STATE_HOME", "linux", map[string]string{"XDG_STATE_HOME": filepath.Join("/", "state")}, filepath.Join("/", "state", "fullharness")},
		{"Linux without XDG_STATE_HOME", "linux", nil, filepath.Join(home, ".local", "state", "fullharness")},
		// The XDG spec says a relative path is invalid and to be ignored.
		{"Linux with a relative XDG_STATE_HOME", "linux", map[string]string{"XDG_STATE_HOME": "state"}, filepath.Join(home, ".local", "state", "fullharness")},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			if got := app.LogDirFor(c.goos, home, env(c.env)); got != c.want {
				t.Errorf("logDirFor(%s) = %q, want %q", c.goos, got, c.want)
			}
		})
	}
}

// oldLogs writes the logs an fh before #481 kept in its config folder.
func oldLogs(t *testing.T, config string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Join(config, "logs"), 0o700); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(config, "fh.log"), "old fh.log\n")
	writeFile(t, filepath.Join(config, "crash.prev.log"), "old crash\n")
	writeFile(t, filepath.Join(config, "watch-start.log"), "old watch start\n")
	writeFile(t, filepath.Join(config, "logs", "abc123.log"), "old stderr\n")
	writeFile(t, filepath.Join(config, "config.toml"), "port = 1\n")
}

func TestMoveLogsMovesTheOldLogsOutOfTheConfigFolder(t *testing.T) {
	t.Parallel()
	config, logs := t.TempDir(), filepath.Join(t.TempDir(), "fullharness")
	oldLogs(t, config)

	if got, err := app.MoveLogs(config, logs); err != nil || got != logs {
		t.Fatalf("MoveLogs = %q, %v; want the log folder", got, err)
	}

	for name, want := range map[string]string{
		"fh.log":                              "old fh.log\n",
		"crash.prev.log":                      "old crash\n",
		"watch-start.log":                     "old watch start\n",
		filepath.Join("logs", "abc123.log"): "old stderr\n",
	} {
		if got := readFile(t, filepath.Join(logs, name)); got != want {
			t.Errorf("%s in the log folder = %q, want %q", name, got, want)
		}
		if _, err := os.Stat(filepath.Join(config, name)); !os.IsNotExist(err) {
			t.Errorf("%s still in the config folder: %v", name, err)
		}
	}
	if _, err := os.Stat(filepath.Join(config, "config.toml")); err != nil {
		t.Errorf("config.toml: %v, want it left in the config folder", err)
	}
	if info, err := os.Stat(logs); err != nil || info.Mode().Perm() != 0o700 {
		t.Errorf("log folder: %v, mode %v, want 0700", err, info.Mode().Perm())
	}
}

func TestMoveLogsMovesNothingOnceTheLogFolderHasAnFhLog(t *testing.T) {
	t.Parallel()
	config, logs := t.TempDir(), t.TempDir()
	oldLogs(t, config)
	writeFile(t, filepath.Join(logs, "fh.log"), "new fh.log\n")

	if got, err := app.MoveLogs(config, logs); err != nil || got != logs {
		t.Fatalf("MoveLogs = %q, %v; want the log folder", got, err)
	}

	if got := readFile(t, filepath.Join(logs, "fh.log")); got != "new fh.log\n" {
		t.Errorf("fh.log in the log folder = %q, want it untouched", got)
	}
	for _, name := range []string{"fh.log", filepath.Join("logs", "abc123.log")} {
		if _, err := os.Stat(filepath.Join(config, name)); err != nil {
			t.Errorf("%s in the config folder: %v, want it left there", name, err)
		}
	}
}

func TestWithALogFolderEveryLogIsThereAndNoneInTheConfigFolder(t *testing.T) {
	t.Parallel()
	sink := newLogSink()
	opts := appOptions(agentDir(t, script{}))
	opts.LogDir = filepath.Join(t.TempDir(), "fullharness")
	opts.Stderr = sink
	f := startFhWith(t, opts)

	_, _, id, _ := newSessionIn(t, f, "")

	wantIn(t, sink.next(t, "fh started"), "logs="+opts.LogDir, "dir="+opts.Dir)
	for _, name := range []string{"fh.log", filepath.Join("logs", id+".log")} {
		if _, err := os.Stat(filepath.Join(opts.LogDir, name)); err != nil {
			t.Errorf("%s in the log folder: %v", name, err)
		}
		if _, err := os.Stat(filepath.Join(opts.Dir, name)); !os.IsNotExist(err) {
			t.Errorf("%s in the config folder: %v, want none", name, err)
		}
	}
}

func TestWithoutALogFolderEveryLogIsInTheConfigFolder(t *testing.T) {
	t.Parallel()
	sink := newLogSink()
	opts := appOptions(agentDir(t, script{}))
	opts.Stderr = sink
	f := startFhWith(t, opts)

	_, _, id, _ := newSessionIn(t, f, "")

	wantIn(t, sink.next(t, "fh started"), "logs="+opts.Dir)
	for _, name := range []string{"fh.log", filepath.Join("logs", id+".log")} {
		if _, err := os.Stat(filepath.Join(opts.Dir, name)); err != nil {
			t.Errorf("%s in the config folder: %v", name, err)
		}
	}
}

func TestASessionOpenBeforeTheMoveKeepsItsEarlierStderr(t *testing.T) {
	t.Parallel()
	f, _, id, _ := sessionAfterRestart(t, script{}, nil)
	f.stop()
	writeFile(t, filepath.Join(f.opts.Dir, "logs", id+".log"), "stderr before the move\n")
	opts := f.opts
	opts.LogDir = filepath.Join(t.TempDir(), "fullharness")
	if _, err := app.MoveLogs(opts.Dir, opts.LogDir); err != nil {
		t.Fatal(err)
	}
	moved := startFhWith(t, opts)
	c := moved.authorisedClient()
	tab := moved.connectTab(c)

	if status, _ := moved.post(c, "/api/sessions/"+id+"/reopen", nil); status != http.StatusAccepted {
		t.Fatalf("reopen: status %d, want 202", status)
	}
	waitState(t, tab, id, "idle")

	if got := readFile(t, filepath.Join(opts.LogDir, "logs", id+".log")); !strings.HasPrefix(got, "stderr before the move\n") {
		t.Errorf("Session log after the move = %q, want the earlier stderr first", got)
	}
}

func TestAMoveThatFailsLogsToTheConfigFolderAndIsFinishedAtTheNextStart(t *testing.T) {
	t.Parallel()
	config, logs := t.TempDir(), t.TempDir()
	oldLogs(t, config)
	// A file where the Session logs' folder goes: no Session log can move.
	blocker := filepath.Join(logs, "logs")
	writeFile(t, blocker, "")

	got, err := app.MoveLogs(config, logs)

	if err == nil || got != config {
		t.Fatalf("MoveLogs = %q, %v; want the config folder and an error", got, err)
	}
	if _, err := os.Stat(filepath.Join(logs, "fh.log")); !os.IsNotExist(err) {
		t.Fatalf("fh.log in the log folder after a failed move: %v, want none", err)
	}

	if err := os.Remove(blocker); err != nil {
		t.Fatal(err)
	}
	got, err = app.MoveLogs(config, logs)

	if err != nil || got != logs {
		t.Fatalf("MoveLogs again = %q, %v; want the log folder", got, err)
	}
	if got := readFile(t, filepath.Join(logs, "logs", "abc123.log")); got != "old stderr\n" {
		t.Errorf("Session log after the second start = %q, want it moved", got)
	}
}
