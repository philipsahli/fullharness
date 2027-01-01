package app_test

import (
	"context"
	"fmt"
	"net"
	"strconv"
	"strings"
	"testing"

	"github.com/philipsahli/fullharness/internal/app"
	"github.com/philipsahli/fullharness/internal/classify"
)

func freePort(t *testing.T) int {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	if err := ln.Close(); err != nil {
		t.Fatal(err)
	}
	return port
}

func TestPortComesFromConfigFile(t *testing.T) {
	dir := t.TempDir()
	port := freePort(t)
	writeConfig(t, dir, fmt.Sprintf("port = %d\n", port))

	f := startFhWith(t, app.Options{Dir: dir})

	if got := f.launchURL().Port(); got != strconv.Itoa(port) {
		t.Fatalf("listening on port %s, want %d from config.toml", got, port)
	}
}

// The Scope check (#572) runs only with a [classifier] in the config; the
// turn-end classifier falls back to the default command without one.
func TestClassifierProviderSaysWhetherTheConfigSetsOne(t *testing.T) {
	t.Parallel()
	empty := t.TempDir()
	p, set, err := app.ClassifierProvider(empty)
	if err != nil {
		t.Fatal(err)
	}
	if set || p.Name() != classify.DefaultName {
		t.Errorf("no config: provider %q, set %v; want the default and not set", p.Name(), set)
	}

	dir := t.TempDir()
	writeConfig(t, dir, "[classifier]\nname = \"claude sonnet\"\ncommand = [\"claude\", \"-p\", \"--model\", \"claude-sonnet-5-5\"]\n")
	p, set, err = app.ClassifierProvider(dir)
	if err != nil {
		t.Fatal(err)
	}
	if !set || p.Name() != "claude sonnet" {
		t.Errorf("with [classifier]: provider %q, set %v; want claude sonnet and set", p.Name(), set)
	}
}

// The cap on Autopilot turns is at least 1 (#354). A 0 is no "use the
// default": fh doesn't start, and says which key is wrong. What a missing
// key and a valid one do is in autopilot_machine_busy_test.go.
func TestMaxTurnsBelow1FailsLaunchAndNamesTheKey(t *testing.T) {
	t.Parallel()
	for _, n := range []int{0, -1} {
		dir := t.TempDir()
		writeConfig(t, dir, fmt.Sprintf("port = 0\n[autopilot]\nmax_turns = %d\n", n))
		inst, err := app.Start(context.Background(), app.Options{Dir: dir, OpenBrowser: func(string) {}})
		if err == nil {
			stopFh(t, inst)
			t.Fatalf("started with max_turns = %d", n)
		}
		for _, want := range []string{"config.toml", "[autopilot]", "max_turns", "at least 1", strconv.Itoa(n)} {
			if !strings.Contains(err.Error(), want) {
				t.Errorf("max_turns = %d: error %q, want it to say %q", n, err, want)
			}
		}
	}
}

func TestInvalidConfigFileFailsLaunch(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	writeConfig(t, dir, "port = \"not a number\"\n")

	_, err := app.Start(context.Background(), app.Options{Dir: dir, OpenBrowser: func(string) {}})

	if err == nil {
		t.Fatal("started with an invalid config.toml")
	}
}
