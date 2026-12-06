// Package proc runs a command whose whole output fh reads after it exited,
// such as gh or the turn-end classifier.
package proc

import (
	"os"
	"os/exec"
	"path/filepath"
)

// Run runs cmd with stdin as its input and returns what it wrote to stdout
// and stderr. err is cmd's own: how it exited, or that its context ended.
//
// The three streams are files, not pipes. With a pipe, os/exec copies the
// output in a goroutine and Wait waits for that copy, so a child that the
// command started and that keeps the pipe open holds Wait after the command
// exited. exec.Cmd.WaitDelay ends that wait, but it then reports a command
// that exited cleanly as failed (exec.ErrWaitDelay) and drops output the
// copy hadn't read yet; on a busy machine the copy alone can take longer
// than the delay (#266). With files Wait ends when the command exits,
// whoever else holds them, and everything the command wrote is there to
// read. A command that hangs is still killed when cmd's context ends.
func Run(cmd *exec.Cmd, stdin string) (stdout, stderr []byte, err error) {
	dir, err := os.MkdirTemp("", "fh-proc-")
	if err != nil {
		return nil, nil, err
	}
	// A child that outlives the command may still hold a file; on the
	// systems fh runs on the folder is removed all the same.
	defer func() { _ = os.RemoveAll(dir) }()

	in, out, errOut := filepath.Join(dir, "stdin"), filepath.Join(dir, "stdout"), filepath.Join(dir, "stderr")
	if err := os.WriteFile(in, []byte(stdin), 0o600); err != nil {
		return nil, nil, err
	}
	inFile, err := os.Open(in)
	if err != nil {
		return nil, nil, err
	}
	defer func() { _ = inFile.Close() }() // only read from
	outFile, err := os.Create(out)
	if err != nil {
		return nil, nil, err
	}
	defer func() { _ = outFile.Close() }() // read back by name below
	errFile, err := os.Create(errOut)
	if err != nil {
		return nil, nil, err
	}
	defer func() { _ = errFile.Close() }() // read back by name below
	cmd.Stdin, cmd.Stdout, cmd.Stderr = inFile, outFile, errFile

	runErr := cmd.Run()
	// stderr only explains a failure: a clean exit whose stderr can't be
	// read is still a clean exit.
	stderr, _ = os.ReadFile(errOut)
	// stdout is read after a failure too: claude prints why it failed
	// there, as JSON.
	stdout, readErr := os.ReadFile(out)
	if runErr != nil {
		return stdout, stderr, runErr
	}
	return stdout, stderr, readErr
}
