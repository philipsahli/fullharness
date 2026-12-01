// Package clilink puts the fh command on the user's PATH: it links the
// binary inside fh.app into a folder such as ~/.local/bin. It is what the
// menu-bar item "Install command-line tool" runs (ADR 0011); users who
// installed the app from the DMG have no other way to get the command, and
// Homebrew users get it from the cask.
package clilink

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
)

// command is the link's name in the folder: what the user types.
const command = "fh"

// Result says what Install did.
type Result struct {
	// Link is the path of the link.
	Link string
	// OnPath is false when the link's folder is not on the user's PATH, so
	// typing fh still finds nothing.
	OnPath bool
}

// Message is what fh tells the user after a successful Install.
func (r Result) Message() string {
	if r.OnPath {
		return fmt.Sprintf("Installed %s. Type fh in a terminal to open fh.", r.Link)
	}
	dir := filepath.Dir(r.Link)
	return fmt.Sprintf("Installed %s, but %s is not on your PATH. Add it in your shell's start file, for example:\n\nexport PATH=\"%s:$PATH\"", r.Link, dir, dir)
}

// Install links target, the fh binary inside the app, as binDir/fh. It
// creates binDir when it is missing and replaces a link that is already
// there, wherever that points: a link from an fh.app that has moved or was
// removed is the usual case. A real file is left alone and reported: it is
// a binary the user put there. pathEnv is the PATH to look binDir up in.
func Install(target, binDir, pathEnv string) (Result, error) {
	if _, err := os.Stat(target); err != nil {
		return Result{}, fmt.Errorf("fh's own binary: %w", err)
	}
	if err := os.MkdirAll(binDir, 0o755); err != nil {
		return Result{}, err
	}
	link := filepath.Join(binDir, command)
	switch info, err := os.Lstat(link); {
	case errors.Is(err, fs.ErrNotExist):
	case err != nil:
		return Result{}, err
	case info.Mode()&os.ModeSymlink == 0:
		return Result{}, fmt.Errorf("%s is a file, not a link; move or remove it, then install again", link)
	}
	// A new link under another name, then a rename: the rename replaces an
	// old link in one step, so there is no moment without an fh command.
	tmp := link + ".new"
	// A link of that name was left by an Install that was interrupted.
	// Anything else there is the user's, and Symlink then fails on it.
	if info, err := os.Lstat(tmp); err == nil && info.Mode()&os.ModeSymlink != 0 {
		_ = os.Remove(tmp) // if it stays, Symlink reports it
	}
	if err := os.Symlink(target, tmp); err != nil {
		return Result{}, err
	}
	if err := os.Rename(tmp, link); err != nil {
		_ = os.Remove(tmp) // the rename error is the one worth reporting
		return Result{}, err
	}
	return Result{Link: link, OnPath: onPath(binDir, pathEnv)}, nil
}

// onPath reports whether dir is one of the folders in pathEnv.
func onPath(dir, pathEnv string) bool {
	dir = filepath.Clean(dir)
	for _, p := range filepath.SplitList(pathEnv) {
		if p != "" && filepath.Clean(p) == dir {
			return true
		}
	}
	return false
}
