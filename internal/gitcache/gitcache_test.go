package gitcache_test

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/philipsahli/fullharness/internal/gitcache"
)

// These tests build a repo's .git folder by hand: Get finds a main tree's
// shared git folder without git, and only stats the files it is given.
// Each test has its own repo, so the cache entries of two tests never meet.

// newRepo returns a folder with an empty .git folder in it.
func newRepo(t *testing.T) string {
	t.Helper()
	repo := t.TempDir()
	if err := os.MkdirAll(filepath.Join(repo, ".git", "refs", "heads"), 0o755); err != nil {
		t.Fatal(err)
	}
	return repo
}

// writeRef writes content to the file at name below repo's .git folder.
func writeRef(t *testing.T, repo, name, content string) {
	t.Helper()
	path := filepath.Join(repo, ".git", filepath.FromSlash(name))
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func removeRef(t *testing.T, repo, name string) {
	t.Helper()
	if err := os.Remove(filepath.Join(repo, ".git", filepath.FromSlash(name))); err != nil {
		t.Fatal(err)
	}
}

// reader counts its calls and answers with the next of its answers; the
// last one repeats.
type reader struct {
	calls   int
	answers []answer
}

type answer struct {
	v   string
	err error
}

func (r *reader) read() (string, error) {
	a := r.answers[min(r.calls, len(r.answers)-1)]
	r.calls++
	return a.v, a.err
}

// get calls gitcache.Get and fails the test on an error.
func get(t *testing.T, repo string, files []string, r *reader) string {
	t.Helper()
	v, err := gitcache.Get(repo, "k", files, r.read)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	return v
}

// clock is a time a test moves by hand.
type clock struct{ t time.Time }

func (c *clock) now() time.Time { return c.t }

func TestGetKeepsTheAnswerWhileTheFilesStayTheSame(t *testing.T) {
	repo := newRepo(t)
	writeRef(t, repo, "refs/heads/main", "1111\n")
	r := &reader{answers: []answer{{v: "main"}, {v: "other"}}}
	files := []string{"refs/heads/main", "packed-refs"} // packed-refs stays missing

	for i := range 3 {
		if got := get(t, repo, files, r); got != "main" {
			t.Fatalf("Get %d = %q, want main", i+1, got)
		}
	}
	if r.calls != 1 {
		t.Errorf("read ran %d times, want 1", r.calls)
	}
}

func TestGetReadsAgainWhenAFileChanges(t *testing.T) {
	repo := newRepo(t)
	writeRef(t, repo, "refs/heads/main", "1111\n")
	r := &reader{answers: []answer{{v: "a"}, {v: "b"}, {v: "c"}, {v: "d"}, {v: "e"}}}
	files := []string{"refs/heads/main", "packed-refs", "refs/remotes/"}
	get(t, repo, files, r)

	// Each content differs in size from the one before, so the stamp
	// differs even on a file system whose times are coarse.
	steps := []struct {
		what   string
		change func()
		want   string
	}{
		{"a named file is rewritten", func() { writeRef(t, repo, "refs/heads/main", "22222\n") }, "b"},
		{"a missing named file appears", func() { writeRef(t, repo, "packed-refs", "# pack-refs\n") }, "c"},
		{"a file appears below a named folder", func() { writeRef(t, repo, "refs/remotes/origin/main", "1111\n") }, "d"},
		{"a file below a named folder goes", func() { removeRef(t, repo, "refs/remotes/origin/main") }, "e"},
	}
	for _, s := range steps {
		s.change()
		if got := get(t, repo, files, r); got != s.want {
			t.Fatalf("after %s: Get = %q, want %q", s.what, got, s.want)
		}
	}
}

func TestGetReadsAgainAfterMaxAge(t *testing.T) {
	c := &clock{t: time.Date(2026, 12, 6, 10, 0, 0, 0, time.UTC)}
	gitcache.SetNow(t, c.now)
	repo := newRepo(t)
	writeRef(t, repo, "refs/heads/main", "1111\n")
	r := &reader{answers: []answer{{v: "first"}, {v: "second"}}}
	files := []string{"refs/heads/main"}

	get(t, repo, files, r)
	c.t = c.t.Add(gitcache.MaxAge - time.Nanosecond)
	if got := get(t, repo, files, r); got != "first" {
		t.Fatalf("just before MaxAge: Get = %q, want first", got)
	}
	c.t = c.t.Add(time.Nanosecond)
	if got := get(t, repo, files, r); got != "second" {
		t.Fatalf("at MaxAge with no file changed: Get = %q, want second", got)
	}
	if r.calls != 2 {
		t.Errorf("read ran %d times, want 2", r.calls)
	}
}

func TestGetFollowsASymbolicRefOneStep(t *testing.T) {
	repo := newRepo(t)
	writeRef(t, repo, "refs/remotes/origin/trunk", "1111\n")
	writeRef(t, repo, "refs/remotes/origin/HEAD", "ref: refs/remotes/origin/trunk\n")
	r := &reader{answers: []answer{{v: "a"}, {v: "b"}, {v: "c"}}}
	files := []string{"refs/remotes/origin/HEAD"}
	get(t, repo, files, r)

	removeRef(t, repo, "refs/remotes/origin/trunk")
	if got := get(t, repo, files, r); got != "b" {
		t.Fatalf("after the target goes: Get = %q, want b", got)
	}
	writeRef(t, repo, "refs/remotes/origin/trunk", "1111\n")
	if got := get(t, repo, files, r); got != "c" {
		t.Fatalf("after the target comes back: Get = %q, want c", got)
	}
}

// A symbolic ref that points at another symbolic ref is followed one step
// only, so a change to the last ref's file goes unseen until MaxAge (#405).
// This records today's behaviour; it is not a decision. git itself never
// writes such a chain for origin/HEAD.
func TestGetFollowsASymbolicRefNoFurtherThanOneStep(t *testing.T) {
	repo := newRepo(t)
	writeRef(t, repo, "refs/remotes/origin/trunk", "1111\n")
	writeRef(t, repo, "refs/remotes/origin/alias", "ref: refs/remotes/origin/trunk\n")
	writeRef(t, repo, "refs/remotes/origin/HEAD", "ref: refs/remotes/origin/alias\n")
	r := &reader{answers: []answer{{v: "a"}, {v: "b"}}}
	files := []string{"refs/remotes/origin/HEAD"}
	get(t, repo, files, r)

	removeRef(t, repo, "refs/remotes/origin/trunk")
	if got := get(t, repo, files, r); got != "a" {
		t.Fatalf("after the second step's target goes: Get = %q, want a (kept)", got)
	}
}

// A failed read is not kept: the next Get reads again (#404).
func TestGetDoesNotKeepAFailedRead(t *testing.T) {
	repo := newRepo(t)
	writeRef(t, repo, "refs/heads/main", "1111\n")
	failed := errors.New("git is busy")
	r := &reader{answers: []answer{{err: failed}, {v: "main"}, {v: "other"}}}
	files := []string{"refs/heads/main"}

	if _, err := gitcache.Get(repo, "k", files, r.read); !errors.Is(err, failed) {
		t.Fatalf("first Get: err = %v, want %v", err, failed)
	}
	if got := get(t, repo, files, r); got != "main" {
		t.Fatalf("Get after a failed read = %q, want main", got)
	}
	if got := get(t, repo, files, r); got != "main" {
		t.Fatalf("third Get = %q, want main (kept)", got)
	}
	if r.calls != 2 {
		t.Errorf("read ran %d times, want 2", r.calls)
	}
}

// An empty answer without an error is a real answer, such as "no remote",
// and is kept like any other.
func TestGetKeepsARealEmptyAnswer(t *testing.T) {
	c := &clock{t: time.Date(2026, 12, 6, 10, 0, 0, 0, time.UTC)}
	gitcache.SetNow(t, c.now)
	repo := newRepo(t)
	writeRef(t, repo, "config", "[core]\n")
	r := &reader{answers: []answer{{v: ""}, {v: "url"}, {v: "url2"}}}
	files := []string{"config"}

	get(t, repo, files, r)
	if got := get(t, repo, files, r); got != "" {
		t.Fatalf("second Get = %q, want the kept empty answer", got)
	}
	writeRef(t, repo, "config", "[core]\n\tbare = false\n")
	if got := get(t, repo, files, r); got != "url" {
		t.Fatalf("after config changed: Get = %q, want url", got)
	}

	r2 := &reader{answers: []answer{{v: ""}, {v: "later"}}}
	repo2 := newRepo(t)
	get(t, repo2, files, r2)
	c.t = c.t.Add(gitcache.MaxAge)
	if got := get(t, repo2, files, r2); got != "later" {
		t.Fatalf("after MaxAge: Get = %q, want later", got)
	}
}
