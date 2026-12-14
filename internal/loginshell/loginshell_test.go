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
// print.
func fakeShell(t *testing.T, body string) string {
	t.Helper()
	shell := filepath.Join(t.TempDir(), "zsh")
	// The proxy variables of the shell running the test are dropped, so
	// only body's are there.
	script := "#!/bin/sh\nunset " + strings.Join(loginshell.Vars, " ") + "\n" + body + "\n[ \"$1\" = -ilc ] || exit 3\nexec /bin/sh -c \"$2\"\n"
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

func TestPickIgnoresWhatTheStartFilesPrint(t *testing.T) {
	// A start file that prints a line like a variable is before the
	// marker, so it is not taken.
	out := "PATH=/wrong\n" + loginshell.Marker + "\nPATH=/usr/bin\nhttp_proxy=http://p.test:8080\nTERM=xterm\n"
	got := loginshell.Pick(out)
	want := map[string]string{"PATH": "/usr/bin", "http_proxy": "http://p.test:8080"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("Pick = %v, want %v", got, want)
	}
	if got := loginshell.Pick(strings.ReplaceAll(out, loginshell.Marker, "")); len(got) != 0 {
		t.Errorf("Pick without the marker = %v, want nothing", got)
	}
}
