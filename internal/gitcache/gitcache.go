// Package gitcache keeps answers that git reads from a few files in a
// repo's shared git folder, such as its default branch (from refs) or its
// remotes (from config), and asks git again only when one of those files
// changed. Every Worktree refresh and every board read asks these
// questions; a stat per file costs far less than starting git, and in
// internal/app's tests these questions were about 40% of all git calls.
package gitcache

import (
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// MaxAge bounds how long an answer is reused although its files didn't
// change, for what the files don't cover: the user's global git config
// (an insteadOf rule rewrites a remote's URL), files a config includes, and
// a file system whose times are too coarse to tell two writes in one
// second apart. It matches the Worktree refresh interval, so such a change
// shows at most one refresh late.
const MaxAge = 10 * time.Second

// RefStores are the files every ref change writes besides a loose ref
// file: packed-refs, when it removes or packs a ref, and the table list of
// a repo with the reftable store, which has no loose ref files.
var RefStores = []string{"packed-refs", "reftable/tables.list"}

// DefaultBranchFiles are the files, relative to the shared git folder,
// that a change to a default branch candidate writes: RefStores and the
// loose ref files of origin/HEAD, origin/main, origin/master, main and
// master. origin/HEAD can point at any branch, such as origin/trunk; Get
// follows it to that branch's file.
var DefaultBranchFiles = []string{
	RefStores[0],
	RefStores[1],
	"refs/remotes/origin/HEAD",
	"refs/remotes/origin/main",
	"refs/remotes/origin/master",
	"refs/heads/main",
	"refs/heads/master",
}

// ConfigFiles is the repo's own config file.
var ConfigFiles = []string{"config"}

// CommonDir is the repo's shared git folder. For a main tree whose .git is
// a folder it is that folder, found without git; otherwise (a linked
// worktree, or a .git file pointing elsewhere) git is asked.
func CommonDir(repo string) (string, error) {
	dotGit := filepath.Join(repo, ".git")
	if info, err := os.Stat(dotGit); err == nil && info.IsDir() {
		// A linked worktree's own git folder has a commondir file; a
		// main tree's .git has none.
		if _, err := os.Stat(filepath.Join(dotGit, "commondir")); os.IsNotExist(err) {
			return filepath.Abs(dotGit)
		}
	}
	cmd := exec.Command("git", "rev-parse", "--path-format=absolute", "--git-common-dir")
	cmd.Dir = repo
	out, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("git rev-parse --git-common-dir in %s: %w", repo, err)
	}
	return strings.TrimSpace(string(out)), nil
}

// Get returns read's answer for repo under key. It reuses the last answer
// while each of files, relative to the repo's shared git folder, has the
// same size, modification time and mode (or is still missing) as before
// that answer was read, for at most MaxAge. A name ending in "/" covers
// every file below that folder. A named file that is a symbolic ref also
// covers the ref file it points to. Without a shared git folder it calls
// read every time. The answer is shared between callers; they must not
// change it.
//
// When read fails, Get returns its error and keeps nothing, so the next
// Get asks git again: a git call that failed once (git busy, the call
// killed) must not stand in for git's answer until MaxAge (#404).
func Get[T any](repo, key string, files []string, read func() (T, error)) (T, error) {
	dir, err := CommonDir(repo)
	if err != nil {
		return read()
	}
	// The stamp is taken before read, so a change while git runs makes
	// the next stamp differ and the next Get read again.
	stamp := stampOf(dir, files)
	k := repo + "\x00" + key
	at := now()
	cache.mu.Lock()
	e, ok := cache.entries[k]
	cache.mu.Unlock()
	if ok && e.stamp == stamp && at.Sub(e.at) < MaxAge {
		return e.v.(T), nil
	}
	v, err := read()
	if err != nil {
		return v, err
	}
	cache.mu.Lock()
	defer cache.mu.Unlock()
	// Drop old answers, such as those of a Project that was removed, so
	// the cache stays as small as the repos in use.
	for k2, e2 := range cache.entries {
		if at.Sub(e2.at) >= MaxAge {
			delete(cache.entries, k2)
		}
	}
	cache.entries[k] = entry{stamp: stamp, at: at, v: v}
	return v, nil
}

// now is the clock Get reads; a test moves it to pass MaxAge without
// waiting (export_test.go).
var now = time.Now

type entry struct {
	stamp string
	at    time.Time
	v     any
}

var cache = struct {
	mu      sync.Mutex
	entries map[string]entry
}{entries: map[string]entry{}}

// stampOf describes each file's size, modification time and mode, or that
// it is missing. git writes a ref or config file by renaming a new file
// over it, which sets a new modification time. A name ending in "/" stands
// for every file below that folder, by name, so a ref added or deleted
// there changes the stamp too.
//
// A named file that is a symbolic ref, such as refs/remotes/origin/HEAD,
// adds the ref file it points to: when that branch is deleted or comes
// back, the symbolic ref's own file stays as it is, but git's answer
// changes. Only one step is followed; packed-refs covers a packed target.
func stampOf(dir string, files []string) string {
	var b strings.Builder
	for _, f := range files {
		path := filepath.Join(dir, filepath.FromSlash(f))
		if !strings.HasSuffix(f, "/") {
			stampFile(&b, path)
			if target := symrefTarget(path); target != "" {
				b.WriteString(target + " ")
				stampFile(&b, filepath.Join(dir, filepath.FromSlash(target)))
			}
			continue
		}
		// The walk itself never fails: a folder it can't read is marked
		// in the stamp instead.
		_ = filepath.WalkDir(path, func(p string, d fs.DirEntry, err error) error {
			if err != nil {
				b.WriteString("!" + p + ";")
				return nil
			}
			if !d.IsDir() {
				b.WriteString(p + " ")
				stampFile(&b, p)
			}
			return nil
		})
	}
	return b.String()
}

func stampFile(b *strings.Builder, path string) {
	info, err := os.Stat(path)
	if err != nil {
		b.WriteString("-;")
		return
	}
	fmt.Fprintf(b, "%d %d %v;", info.Size(), info.ModTime().UnixNano(), info.Mode())
}

// symrefTarget is the ref a loose symbolic ref file points to
// ("ref: refs/remotes/origin/trunk"), or "" for any other file. A file
// longer than a ref name can be (config, packed-refs) is not read.
func symrefTarget(path string) string {
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() || info.Size() > 1024 {
		return ""
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	target, ok := strings.CutPrefix(strings.TrimSpace(string(b)), "ref: ")
	if !ok || !filepath.IsLocal(filepath.FromSlash(target)) {
		return ""
	}
	return target
}
