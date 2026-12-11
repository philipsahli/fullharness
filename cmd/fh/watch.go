package main

import (
	"flag"
	"os"
	"os/exec"
	"syscall"

	"github.com/philipsahli/fullharness/internal/app"
	"github.com/philipsahli/fullharness/internal/watch"
)

// runWatch is "fh watch": the Watch window on the fh that runs for --dir
// (Spec #705). With no fh running there, it starts one detached from the
// terminal. Closing the window leaves fh running.
func runWatch(args []string) error {
	fs := flag.NewFlagSet("fh watch", flag.ContinueOnError)
	dir := fs.String("dir", "", "config and state folder of the fh to watch (default ~/.config/fullharness)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *dir == "" {
		d, err := app.DefaultDir()
		if err != nil {
			return err
		}
		*dir = d
	}
	return watch.Run(watch.Options{
		Find: func() (watch.Endpoint, bool) {
			port, token, ok := app.ReadLaunch(*dir)
			return watch.Endpoint{Port: port, Token: token}, ok
		},
		Start: func() (<-chan error, error) { return startDetached(*dir) },
		In:    os.Stdin,
		Out:   os.Stdout,
		Bell:  os.Stderr,
	})
}

// startDetached starts this fh executable for dir in a session of its own,
// with no terminal: closing the window or the terminal doesn't stop it.
// It logs to fh.log in dir, as every fh does. --browser keeps the app
// build from opening a window; --no-open keeps it from opening a tab.
// The channel gets the fh's exit, for a start that fails.
func startDetached(dir string) (<-chan error, error) {
	exe, err := os.Executable()
	if err != nil {
		return nil, err
	}
	cmd := exec.Command(exe, "--no-open", "--browser", "--dir", dir)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	// No stdin, stdout or stderr: they would tie fh to this terminal. A
	// pipe would end when fh watch exits, and fh's next write would fail.
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	exited := make(chan error, 1)
	go func() { exited <- cmd.Wait() }()
	return exited, nil
}
