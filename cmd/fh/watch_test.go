package main

import (
	"bytes"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	"github.com/philipsahli/fullharness/internal/app"
)

// runMainEnv makes the test binary run fh's main instead of the tests, so
// a test can run "fh watch" as its own process, and so can the fh that
// fh watch starts (it starts its own executable).
const runMainEnv = "FH_TEST_RUN_MAIN"

func TestMain(m *testing.M) {
	if os.Getenv(runMainEnv) == "1" {
		main() // exits non-zero itself on an error
		os.Exit(0)
	}
	os.Exit(m.Run())
}

// budget bounds each wait; a passing test goes on as soon as the thing
// happens.
const budget = 60 * time.Second

// syncBuffer is the window's output, written by the process and read by
// the test.
type syncBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuffer) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

func waitUntil(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(budget)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("waited %s for %s", budget, what)
		}
		// A poll inside a deadline loop: the other process gives no
		// channel to wait on, only its output and its files.
		time.Sleep(50 * time.Millisecond) //nolint:forbidigo // poll in a deadline loop
	}
}

// startedPID is the process ID fh watch printed for the fh it started, 0
// when it started none.
var startedPID = regexp.MustCompile(`starting fh \(pid (\d+)\)`)

func pidIn(out string) int {
	m := startedPID.FindStringSubmatch(out)
	if m == nil {
		return 0
	}
	pid, _ := strconv.Atoi(m[1]) // \d+ always parses
	return pid
}

// alive reports whether process pid still exists.
func alive(pid int) bool {
	return syscall.Kill(pid, 0) == nil
}

// watchProcess is "fh watch --dir dir" as its own process, with the
// window's output in out.
type watchProcess struct {
	cmd    *exec.Cmd
	stdin  interface{ Write([]byte) (int, error) }
	out    *syncBuffer
	exited chan error
}

// startWatch runs fh watch for dir. Its cleanup kills the window if it
// still runs, and stops the fh it started: as Ctrl-C would when that fh
// wrote its launch.json, else (an fh that hangs before) with SIGKILL, by
// the PID fh watch printed.
func startWatch(t *testing.T, dir string) *watchProcess {
	t.Helper()
	w := &watchProcess{cmd: exec.Command(os.Args[0], "watch", "--dir", dir), out: &syncBuffer{}, exited: make(chan error, 1)}
	w.cmd.Env = append(os.Environ(), runMainEnv+"=1")
	stdin, err := w.cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	w.stdin = stdin
	w.cmd.Stdout, w.cmd.Stderr = w.out, w.out
	if err := w.cmd.Start(); err != nil {
		t.Fatal(err)
	}
	go func() { w.exited <- w.cmd.Wait() }()
	t.Cleanup(func() { // registered after TempDir's, so it runs first
		_ = w.cmd.Process.Kill() // fails when the window already closed
		if err := <-w.exited; err != nil {
			t.Logf("fh watch ended: %v", err) // killed here, or the test checked it
		}
		if li, ok := app.ReadLaunch(dir); ok {
			if err := syscall.Kill(li.PID, syscall.SIGTERM); err == nil {
				waitUntil(t, "fh to stop", func() bool {
					_, ok := app.ReadLaunch(dir)
					return !ok
				})
			}
		}
		if pid := pidIn(w.out.String()); pid != 0 && alive(pid) {
			_ = syscall.Kill(pid, syscall.SIGKILL) // it may exit between the check and here
		}
	})
	return w
}

// wait returns fh watch's exit, failing the test after budget.
func (w *watchProcess) wait(t *testing.T) error {
	t.Helper()
	select {
	case err := <-w.exited:
		w.exited <- err // for the cleanup
		return err
	case <-time.After(budget):
		t.Fatalf("fh watch didn't end\n%s", w.out.String())
		return nil
	}
}

// configDir is a temp config folder for a test fh with config.toml.
func configDir(t *testing.T, config string) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "config.toml"), []byte(config), 0o600); err != nil {
		t.Fatal(err)
	}
	return dir
}

// With no fh running, fh watch starts one for its --dir, detached from the
// terminal, and attaches to it. q closes the window; that fh runs on.
func TestWatchStartsFhThatOutlivesTheWindow(t *testing.T) {
	// Any free port, so the test never meets the user's fh on 4815.
	dir := configDir(t, "port = 0\n")
	w := startWatch(t, dir)

	waitUntil(t, "the window to attach to the fh it started", func() bool {
		return strings.Contains(w.out.String(), "connected to fh on")
	})
	li, ok := app.ReadLaunch(dir)
	if !ok {
		t.Fatal("no launch.json for the fh fh watch started")
	}
	if pid := pidIn(w.out.String()); pid != li.PID {
		t.Fatalf("fh watch said it started pid %d; launch.json names %d", pid, li.PID)
	}

	if _, err := w.stdin.Write([]byte("q")); err != nil {
		t.Fatal(err)
	}
	if err := w.wait(t); err != nil {
		t.Fatalf("fh watch: %v\n%s", err, w.out.String())
	}

	// The window is gone; its fh answers still.
	if !li.Answers() {
		t.Fatal("the fh fh watch started stopped with the window")
	}

	// It runs in a session of its own, so closing the terminal doesn't
	// hang it up either.
	sid, err := unix.Getsid(li.PID) // syscall has Getsid on macOS only
	if err != nil {
		t.Fatal(err)
	}
	if sid != li.PID {
		t.Fatalf("fh %d is in session %d, want a session of its own", li.PID, sid)
	}
}

// An fh that fails at its start: fh watch says so and names the file
// with what that fh printed.
func TestWatchReportsAnFhThatFailsToStart(t *testing.T) {
	dir := configDir(t, "port = \"not a number\"\n")
	w := startWatch(t, dir)
	err := w.wait(t)
	var exit *exec.ExitError
	if !errors.As(err, &exit) {
		t.Fatalf("fh watch: %v, want a non-zero exit\n%s", err, w.out.String())
	}
	logPath := filepath.Join(dir, startLogName)
	if !strings.Contains(w.out.String(), logPath) {
		t.Fatalf("fh watch's error doesn't name %s:\n%s", logPath, w.out.String())
	}
	b, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), "config.toml") {
		t.Fatalf("%s doesn't hold fh's error:\n%s", logPath, b)
	}
}
