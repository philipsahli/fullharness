package main

import (
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"

	"github.com/philipsahli/fullharness/internal/app"
	"github.com/philipsahli/fullharness/internal/watch"
)

// startLogName, in fh's log folder, gets the stdout and stderr of the fh that
// fh watch starts. fh.log can't take them: fh logs each line to both
// stderr and fh.log, so every line would be there twice. An error before
// fh opens fh.log, such as a bad config.toml, is only here.
const startLogName = "watch-start.log"

// runWatch is "fh watch": the Watch window on the fh that runs for --dir
// (Spec #705). With no fh running there, it starts one detached from the
// terminal. Closing the window leaves fh running.
func runWatch(args []string) error {
	fs := flag.NewFlagSet("fh watch", flag.ContinueOnError)
	dir := fs.String("dir", "", "config and state folder of the fh to watch (default ~/.config/fullharness)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	config, logs, err := configAndLogDirs(*dir)
	if err != nil {
		return err
	}
	startLog := filepath.Join(logs, startLogName)
	return watch.Run(watch.Options{
		Find:     func() (app.Launch, bool) { return app.ReadLaunch(config) },
		Start:    func() (int, <-chan error, error) { return startDetached(*dir, config, startLog) },
		StartLog: fmt.Sprintf("%s and %s", startLog, filepath.Join(logs, "fh.log")),
		Open:     openURL,
		In:       os.Stdin,
		Out:      os.Stdout,
		Bell:     os.Stderr,
	})
}

// startDetached starts this fh executable for the config folder config in
// a session of its own, with no terminal: closing the window or the
// terminal doesn't stop it. It passes --dir only when fh watch got one
// (dirFlag): an fh started with --dir keeps its logs in that folder, not
// in the OS's log folder (#481).
// Its stdout and stderr go to logPath, a file, never a pipe: a pipe would
// end when fh watch exits, and fh's next write would fail. --browser keeps
// the app build from opening a window; --no-open keeps it from opening a
// tab. It returns the fh's PID, and a channel that gets its exit, for a
// start that fails.
func startDetached(dirFlag, config, logPath string) (int, <-chan error, error) {
	exe, err := os.Executable()
	if err != nil {
		return 0, nil, err
	}
	if err := os.MkdirAll(filepath.Dir(logPath), 0o700); err != nil {
		return 0, nil, err
	}
	log, err := os.OpenFile(logPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return 0, nil, err
	}
	defer func() { _ = log.Close() }() // the child holds its own copy
	args := []string{"--no-open", "--browser"}
	if dirFlag != "" {
		args = append(args, "--dir", dirFlag)
	}
	cmd := exec.Command(exe, args...)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	cmd.Stdout, cmd.Stderr = log, log
	if err := cmd.Start(); err != nil {
		return 0, nil, err
	}
	// The PID before the window takes the screen: it is the one thing
	// that finds an fh which hangs before it writes launch.json.
	fmt.Fprintf(os.Stderr, "fh watch: starting fh (pid %d) for %s\n", cmd.Process.Pid, config)
	exited := make(chan error, 1)
	go func() { exited <- cmd.Wait() }()
	return cmd.Process.Pid, exited, nil
}
