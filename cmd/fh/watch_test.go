package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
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

// launchPID is the process ID in dir's launch.json, 0 when there is none.
func launchPID(dir string) int {
	var li struct {
		PID int `json:"pid"`
	}
	b, err := os.ReadFile(filepath.Join(dir, "launch.json"))
	if err != nil || json.Unmarshal(b, &li) != nil {
		return 0
	}
	return li.PID
}

// stopFh stops the fh that runs for dir, as Ctrl-C would, and waits until
// it removed its launch.json.
func stopFh(t *testing.T, dir string) {
	t.Helper()
	pid := launchPID(dir)
	if pid == 0 {
		return // none runs
	}
	if err := syscall.Kill(pid, syscall.SIGTERM); err != nil {
		t.Errorf("stop fh %d: %v", pid, err)
		return
	}
	waitUntil(t, "fh to stop", func() bool {
		_, err := os.Stat(filepath.Join(dir, "launch.json"))
		return os.IsNotExist(err)
	})
}

// With no fh running, fh watch starts one for its --dir, detached from the
// terminal, and attaches to it. q closes the window; that fh runs on.
func TestWatchStartsFhThatOutlivesTheWindow(t *testing.T) {
	dir := t.TempDir()
	// Any free port, so the test never meets the user's fh on 4815.
	if err := os.WriteFile(filepath.Join(dir, "config.toml"), []byte("port = 0\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { stopFh(t, dir) }) // runs before TempDir's removal

	cmd := exec.Command(os.Args[0], "watch", "--dir", dir)
	cmd.Env = append(os.Environ(), runMainEnv+"=1")
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	var out syncBuffer
	cmd.Stdout, cmd.Stderr = &out, &out
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	exited := make(chan error, 1)
	go func() { exited <- cmd.Wait() }()

	waitUntil(t, "the window to attach to the fh it started", func() bool {
		return strings.Contains(out.String(), "connected to fh on")
	})
	port, token, ok := app.ReadLaunch(dir)
	if !ok {
		t.Fatal("no launch.json for the fh fh watch started")
	}

	if _, err := stdin.Write([]byte("q")); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-exited:
		if err != nil {
			t.Fatalf("fh watch: %v\n%s", err, out.String())
		}
	case <-time.After(budget):
		_ = cmd.Process.Kill()
		t.Fatalf("q didn't close the window\n%s", out.String())
	}

	// The window is gone; its fh answers still.
	req, err := http.NewRequest(http.MethodGet, fmt.Sprintf("http://127.0.0.1:%d/api/state", port), nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("the fh fh watch started stopped with the window: %v", err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /api/state: %s", resp.Status)
	}

	// It runs in a session of its own, so closing the terminal doesn't
	// hang it up either.
	pid := launchPID(dir)
	sid, err := unix.Getsid(pid) // syscall has Getsid on macOS only
	if err != nil {
		t.Fatal(err)
	}
	if sid != pid {
		t.Fatalf("fh %d is in session %d, want a session of its own", pid, sid)
	}
}
