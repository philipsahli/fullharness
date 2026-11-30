// Package gitcache keeps answers that git reads from a few files in a
// repo's shared git folder, such as its default branch (from refs) or its
// remotes (from config), and asks git again only when one of those files
// changed. Every Worktree refresh and every board read asks these
// questions; a stat per file costs far less than starting git, and in
// internal/app's tests these questions were about 40% of all git calls.
package gitcache

import (
	"fmt"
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

// RefFiles are the files, relative to the shared git folder, that every
// ref change in the default branch candidates writes: the loose ref files
// of origin/HEAD, origin/main, origin/master, main and master, packed-refs,
// and the reftable store's table list.
var RefFiles = []string{
	"packed-refs",
	"reftable/tables.list",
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
// that answer was read, for at most MaxAge. Without a shared git folder it
// calls read every time.
func Get[T any](repo, key string, files []string, read func() T) T {
	dir, err := CommonDir(repo)
	if err != nil {
		return read()
	}
	// The stamp is taken before read, so a change while git runs makes
	// the next stamp differ and the next Get read again.
	stamp := stampOf(dir, files)
	k := repo + "\x00" + key
	now := time.Now()
	cache.mu.Lock()
	e, ok := cache.entries[k]
	cache.mu.Unlock()
	if ok && e.stamp == stamp && now.Sub(e.at) < MaxAge {
		return e.v.(T)
	}
	v := read()
	cache.mu.Lock()
	defer cache.mu.Unlock()
	// Drop old answers, such as those of a Project that was removed, so
	// the cache stays as small as the repos in use.
	for k2, e2 := range cache.entries {
		if now.Sub(e2.at) >= MaxAge {
			delete(cache.entries, k2)
		}
	}
	cache.entries[k] = entry{stamp: stamp, at: now, v: v}
	return v
}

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
// over it, which sets a new modification time.
func stampOf(dir string, files []string) string {
	var b strings.Builder
	for _, f := range files {
		info, err := os.Stat(filepath.Join(dir, filepath.FromSlash(f)))
		if err != nil {
			b.WriteString("-;")
			continue
		}
		fmt.Fprintf(&b, "%d %d %v;", info.Size(), info.ModTime().UnixNano(), info.Mode())
	}
	return b.String()
}
