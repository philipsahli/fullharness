package clilink_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/philipsahli/fullharness/internal/clilink"
)

// appBinary writes a stand-in for fh.app/Contents/MacOS/fh and returns its
// path.
func appBinary(t *testing.T, name string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), name, "Contents", "MacOS", "fh")
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	return p
}

func linkTarget(t *testing.T, link string) string {
	t.Helper()
	got, err := os.Readlink(link)
	if err != nil {
		t.Fatalf("%s is not a link: %v", link, err)
	}
	return got
}

func TestInstallLinksTheAppBinaryIntoAFolderItCreates(t *testing.T) {
	t.Parallel()
	target := appBinary(t, "fh.app")
	binDir := filepath.Join(t.TempDir(), ".local", "bin") // does not exist yet

	res, err := clilink.Install(target, binDir, binDir+":/usr/bin")
	if err != nil {
		t.Fatal(err)
	}

	link := filepath.Join(binDir, "fh")
	if res.Link != link {
		t.Errorf("Link = %q, want %q", res.Link, link)
	}
	if got := linkTarget(t, link); got != target {
		t.Errorf("link points to %q, want %q", got, target)
	}
	if !res.OnPath {
		t.Error("OnPath = false, want true: the folder is on PATH")
	}
	if msg := res.Message(); !strings.Contains(msg, link) || strings.Contains(msg, "PATH") {
		t.Errorf("message %q: want the link and nothing about PATH", msg)
	}
}

func TestInstallReplacesAStaleLink(t *testing.T) {
	t.Parallel()
	binDir := t.TempDir()
	link := filepath.Join(binDir, "fh")
	target := appBinary(t, "fh.app")
	old := appBinary(t, "old.app")

	for name, stale := range map[string]string{
		"to another fh.app":      old,
		"to a file that is gone": filepath.Join(t.TempDir(), "gone", "fh"),
	} {
		_ = os.Remove(link) // absent on the first round
		if err := os.Symlink(stale, link); err != nil {
			t.Fatal(err)
		}

		if _, err := clilink.Install(target, binDir, binDir); err != nil {
			t.Fatalf("link %s: %v", name, err)
		}

		if got := linkTarget(t, link); got != target {
			t.Errorf("link %s: now points to %q, want %q", name, got, target)
		}
	}
	entries, err := os.ReadDir(binDir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 {
		t.Errorf("%s holds %d entries, want only fh", binDir, len(entries))
	}
}

func TestInstallTwiceKeepsTheLink(t *testing.T) {
	t.Parallel()
	target := appBinary(t, "fh.app")
	binDir := t.TempDir()

	for range 2 {
		if _, err := clilink.Install(target, binDir, binDir); err != nil {
			t.Fatal(err)
		}
	}

	if got := linkTarget(t, filepath.Join(binDir, "fh")); got != target {
		t.Errorf("link points to %q, want %q", got, target)
	}
}

// A real file named fh is the user's own binary (the tar.gz one, or make
// install); fh says so and leaves it alone.
func TestInstallRefusesToReplaceARealFile(t *testing.T) {
	t.Parallel()
	target := appBinary(t, "fh.app")
	binDir := t.TempDir()
	own := filepath.Join(binDir, "fh")
	if err := os.WriteFile(own, []byte("the user's own fh"), 0o755); err != nil {
		t.Fatal(err)
	}

	_, err := clilink.Install(target, binDir, binDir)

	if err == nil || !strings.Contains(err.Error(), own) {
		t.Fatalf("err = %v, want one that names %s", err, own)
	}
	b, rerr := os.ReadFile(own)
	if rerr != nil {
		t.Fatal(rerr)
	}
	if string(b) != "the user's own fh" {
		t.Errorf("the file now holds %q", b)
	}
	if _, lerr := os.Readlink(own); lerr == nil {
		t.Error("the file was replaced by a link")
	}
}

func TestInstallWarnsWhenTheFolderIsNotOnPath(t *testing.T) {
	t.Parallel()
	target := appBinary(t, "fh.app")
	binDir := t.TempDir()

	for _, tc := range []struct {
		path   string
		onPath bool
	}{
		{"/usr/bin:/bin", false},
		{"", false},
		{binDir + "x:/usr/bin", false},
		{"/usr/bin:" + binDir, true},
		{"/usr/bin:" + binDir + "/:/bin", true}, // a trailing slash is the same folder
	} {
		res, err := clilink.Install(target, binDir, tc.path)
		if err != nil {
			t.Fatal(err)
		}
		if res.OnPath != tc.onPath {
			t.Errorf("PATH %q: OnPath = %v, want %v", tc.path, res.OnPath, tc.onPath)
		}
		warns := strings.Contains(res.Message(), "not on your PATH")
		if warns == tc.onPath {
			t.Errorf("PATH %q: message %q; warning = %v, want %v", tc.path, res.Message(), warns, !tc.onPath)
		}
	}
}

func TestInstallSaysWhyItCouldNotLink(t *testing.T) {
	t.Parallel()
	target := appBinary(t, "fh.app")
	// A file where the folder should be: no folder can be made there.
	blocker := filepath.Join(t.TempDir(), "local")
	if err := os.WriteFile(blocker, nil, 0o644); err != nil {
		t.Fatal(err)
	}

	if _, err := clilink.Install(target, filepath.Join(blocker, "bin"), ""); err == nil {
		t.Fatal("err = nil, want the reason the folder could not be made")
	}

	if _, err := clilink.Install(filepath.Join(t.TempDir(), "missing", "fh"), t.TempDir(), ""); err == nil {
		t.Fatal("err = nil, want an error: there is no binary to link to")
	}
}
