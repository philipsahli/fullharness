// Package proc runs a command whose whole output fh reads after it exited,
// such as gh or the turn-end classifier.
package proc

import (
	"io"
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

	open := func(name string) (*os.File, error) {
		return os.OpenFile(filepath.Join(dir, name), os.O_RDWR|os.O_CREATE|os.O_EXCL, 0o600)
	}
	var files [3]*os.File
	defer func() {
		for _, f := range files {
			if f != nil {
				_ = f.Close() // read already, or never used
			}
		}
	}()
	for i, name := range []string{"stdin", "stdout", "stderr"} {
		if files[i], err = open(name); err != nil {
			return nil, nil, err
		}
	}
	in, out, errOut := files[0], files[1], files[2]
	if _, err := in.WriteString(stdin); err != nil {
		return nil, nil, err
	}
	// The command reads from the file's offset, which it shares with fh.
	if _, err := in.Seek(0, io.SeekStart); err != nil {
		return nil, nil, err
	}
	cmd.Stdin, cmd.Stdout, cmd.Stderr = in, out, errOut

	runErr := cmd.Run()
	// Read both even after a failure: stderr says why the command failed.
	stdout, outErr := os.ReadFile(out.Name())
	stderr, errErr := os.ReadFile(errOut.Name())
	if runErr != nil {
		return stdout, stderr, runErr
	}
	if outErr != nil {
		return nil, stderr, outErr
	}
	return stdout, stderr, errErr
}
