package loginshell_test

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/philipsahli/fullharness/internal/loginshell"
)

// fakeShell writes a shell that runs its -ilc command with body's
// variables set, as a login shell runs its start files first, which may
// print. What the command prints is also kept in <shell>.out.
func fakeShell(t *testing.T, body string) string {
	t.Helper()
	shell := filepath.Join(t.TempDir(), "zsh")
	// The proxy variables of the shell running the test are dropped, so
	// only body's are there.
	script := "#!/bin/sh\nunset " + strings.Join(loginshell.Vars, " ") + "\n" + body + "\n[ \"$1\" = -ilc ] || exit 3\n/bin/sh -c \"$2\" > \"$0.out\"; s=$?; cat \"$0.out\"; exit $s\n"
	if err := os.WriteFile(shell, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	return shell
}

func TestReadTakesPathAndTheProxyVariables(t *testing.T) {
	shell := fakeShell(t, `echo 'Welcome back'
PATH=/opt/tools/bin:/usr/bin:/bin
https_proxy=http://proxy.test:3128 ALL_PROXY=socks5://proxy.test:1080 no_proxy=localhost,.internal
HOME_ONLY=not-taken
export PATH https_proxy ALL_PROXY no_proxy HOME_ONLY`)

	got, err := loginshell.Read(context.Background(), shell)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{
		"PATH":        "/opt/tools/bin:/usr/bin:/bin",
		"https_proxy": "http://proxy.test:3128",
		"ALL_PROXY":   "socks5://proxy.test:1080",
		"no_proxy":    "localhost,.internal",
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("Read = %v, want %v", got, want)
	}
}

func TestReadFailsWithoutAnAbsolutePath(t *testing.T) {
	for name, body := range map[string]string{
		"relative PATH": "PATH=bin; export PATH",
		"shell fails":   "exit 1",
	} {
		t.Run(name, func(t *testing.T) {
			if got, err := loginshell.Read(context.Background(), fakeShell(t, body)); err == nil {
				t.Errorf("Read = %v, want an error", got)
			}
		})
	}
}

func TestReadIgnoresWhatTheStartFilesPrint(t *testing.T) {
	// A start file that prints a line like a variable prints it before
	// fh's command runs, so it is not taken.
	shell := fakeShell(t, `echo PATH=/wrong; echo http_proxy=http://wrong.test
PATH=/usr/bin:/bin; export PATH`)
	got, err := loginshell.Read(context.Background(), shell)
	if err != nil {
		t.Fatal(err)
	}
	if want := map[string]string{"PATH": "/usr/bin:/bin"}; !reflect.DeepEqual(got, want) {
		t.Errorf("Read = %v, want %v", got, want)
	}
}

// macOS grep reads GREP_OPTIONS; a start file that sets --color=always
// would colour the lines so that none is read as a variable.
func TestReadIgnoresGrepOptionsFromTheStartFiles(t *testing.T) {
	shell := fakeShell(t, `PATH=/usr/bin:/bin GREP_OPTIONS=--color=always GREP_COLOR='01;31' GREP_COLORS='mt=01;31'
export PATH GREP_OPTIONS GREP_COLOR GREP_COLORS`)
	got, err := loginshell.Read(context.Background(), shell)
	if err != nil {
		t.Fatal(err)
	}
	if got["PATH"] != "/usr/bin:/bin" {
		t.Errorf("PATH = %q, want /usr/bin:/bin", got["PATH"])
	}
}

// What the shell prints goes through a file (internal/proc); a token the
// start files export must not be in it.
func TestReadLetsTheShellPrintOnlyItsVariables(t *testing.T) {
	shell := fakeShell(t, `PATH=/usr/bin:/bin GH_TOKEN=ghp_secret; export PATH GH_TOKEN`)
	if _, err := loginshell.Read(context.Background(), shell); err != nil {
		t.Fatal(err)
	}
	out, err := os.ReadFile(shell + ".out")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(out), "ghp_secret") || !strings.Contains(string(out), "PATH=/usr/bin:/bin") {
		t.Errorf("the shell printed %q, want PATH and no GH_TOKEN", out)
	}
}
