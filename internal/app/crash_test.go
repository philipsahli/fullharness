package app_test

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/philipsahli/fullharness/internal/app"
)

// A crash ends the process, and where the runtime writes it is set for the
// whole process, so these tests run the test binary again as a helper: one
// fh launch that keeps crashes in the folder and then crashes or exits.
const (
	crashHelperDir   = "FH_TEST_CRASH_DIR"
	crashHelperPanic = "FH_TEST_CRASH_PANIC"
)

// crashHelper is that launch. TestMain calls it first; it returns at once
// in the test process itself.
func crashHelper() {
	dir := os.Getenv(crashHelperDir)
	if dir == "" {
		return
	}
	previous, err := app.KeepCrashes(dir)
	if err != nil {
		fmt.Fprintln(os.Stderr, "keep crashes:", err)
		os.Exit(3)
	}
	fmt.Print(previous)
	if msg := os.Getenv(crashHelperPanic); msg != "" {
		panic(msg)
	}
	os.Exit(0)
}

// launchThatCrashes runs one launch in dir that panics with msg.
func launchThatCrashes(t *testing.T, dir, msg string) {
	t.Helper()
	cmd := exec.Command(os.Args[0])
	cmd.Env = append(os.Environ(), crashHelperDir+"="+dir, crashHelperPanic+"="+msg)
	if out, err := cmd.CombinedOutput(); err == nil {
		t.Fatalf("the launch did not crash: %s", out)
	}
}

// launchThatExits runs one launch in dir that exits cleanly, and returns
// the file it says holds the crash of the run before it.
func launchThatExits(t *testing.T, dir string) string {
	t.Helper()
	cmd := exec.Command(os.Args[0])
	cmd.Env = append(os.Environ(), crashHelperDir+"="+dir)
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("launch: %v", err)
	}
	return string(out)
}

func readFile(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestACrashLeavesItsStackInCrashLog(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()

	launchThatCrashes(t, dir, "crashed on purpose")

	path := filepath.Join(dir, "crash.log")
	stack := readFile(t, path)
	for _, want := range []string{"panic: crashed on purpose", "goroutine "} {
		if !strings.Contains(stack, want) {
			t.Errorf("crash.log has no %q:\n%s", want, stack)
		}
	}
	if runtime.GOOS != "windows" { // Windows has no such file modes
		if info, err := os.Stat(path); err != nil || info.Mode().Perm() != 0o600 {
			t.Errorf("crash.log: %v %v, want mode 0600", err, info)
		}
	}
}

func TestTheStartAfterACrashKeepsTheStackAndLogsWhereItIs(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	launchThatCrashes(t, dir, "crashed on purpose")

	previous := launchThatExits(t, dir)

	if want := filepath.Join(dir, "crash.prev.log"); previous != want {
		t.Fatalf("previous crash = %q, want %q", previous, want)
	}
	if stack := readFile(t, previous); !strings.Contains(stack, "panic: crashed on purpose") {
		t.Errorf("crash.prev.log does not hold the crash:\n%s", stack)
	}
	if now := readFile(t, filepath.Join(dir, "crash.log")); now != "" {
		t.Errorf("crash.log of the run that did not crash holds:\n%s", now)
	}

	// fh logs the line while it starts, so it is in fh.log by now.
	opts := appOptions(dir)
	opts.PreviousCrash = previous
	startFhWith(t, opts)
	log := readFile(t, filepath.Join(dir, "fh.log"))
	line := lineWith(log, "previous run crashed")
	for _, want := range []string{"level=ERROR", "file=" + previous} {
		if !strings.Contains(line, want) {
			t.Errorf("fh.log line %q: no %q", line, want)
		}
	}
}

func TestAStartAfterARunThatDidNotCrashLogsNoCrash(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	launchThatExits(t, dir)

	previous := launchThatExits(t, dir)

	if previous != "" {
		t.Errorf("previous crash = %q, want none", previous)
	}
	opts := appOptions(dir)
	opts.PreviousCrash = previous
	startFhWith(t, opts)
	if log := readFile(t, filepath.Join(dir, "fh.log")); strings.Contains(log, "previous run crashed") {
		t.Errorf("fh.log reports a crash:\n%s", log)
	}
}

func TestOnlyTheLastCrashIsKept(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	launchThatCrashes(t, dir, "first crash")
	launchThatCrashes(t, dir, "second crash")

	previous := launchThatExits(t, dir)

	stack := readFile(t, previous)
	if !strings.Contains(stack, "panic: second crash") || strings.Contains(stack, "first crash") {
		t.Errorf("crash.prev.log, want only the second crash:\n%s", stack)
	}
}

// lineWith returns the first line of log that contains part, or "".
func lineWith(log, part string) string {
	for line := range strings.SplitSeq(log, "\n") {
		if strings.Contains(line, part) {
			return line
		}
	}
	return ""
}
