package project

import (
	"reflect"
	"slices"
	"time"

	"github.com/philipsahli/fullharness/internal/gitremote"
	"github.com/philipsahli/fullharness/internal/worktree"
)

// fetchFailure is a Project's last fetch that failed: git's message, and
// when the good fetch before it was, which the failure's empty FETCH_HEAD
// no longer tells.
type fetchFailure struct {
	message string
	goodAt  *time.Time // nil: no good fetch since fh started, or ever
}

// BeforeFetch sets a function that runs right before each git fetch, in
// that fetch's goroutine; tests use it to count fetches and hold one open.
func (r *Registry) BeforeFetch(f func(repo string)) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.beforeFetch = f
}

// FetchAll starts `git fetch --prune origin` in each Project whose origin is
// on GitHub, in its own goroutine, so a branch merged on GitHub reads merged
// without a fetch by hand (ADR-0017). A Project whose fetch still runs
// starts no second one. When a fetch ends, the Project is read again and
// carries git's message if it failed. Close cancels running fetches.
func (r *Registry) FetchAll() {
	for _, p := range r.List() {
		if !p.Missing {
			r.fetch(p.Path)
		}
	}
}

func (r *Registry) fetch(repo string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed || r.gitFetching[repo] != nil {
		return
	}
	done := r.startFetchLocked(repo)
	go r.runFetch(repo, done)
}

// FetchNow fetches repo as FetchAll does, but before it returns, for the
// remove request's merged check (#566). It returns git's message when the
// fetch failed, "" when it worked or repo isn't fetched (no GitHub origin).
// When a fetch of repo already runs, it waits for that one instead of
// starting a second, and that one's result is the answer. A good fetch
// that ended less than fresh ago is the answer too, with no new one: the
// Remove dialog's request fetches, and its confirm seconds later needn't.
func (r *Registry) FetchNow(repo string, fresh time.Duration) string {
	r.mu.Lock()
	if r.closed {
		r.mu.Unlock()
		return ""
	}
	if at, ok := r.fetchedOK[repo]; ok && r.gitFetching[repo] == nil && time.Since(at) < fresh {
		r.mu.Unlock()
		return ""
	}
	if running := r.gitFetching[repo]; running != nil {
		r.mu.Unlock()
		select {
		case <-running:
		case <-r.ctx.Done():
			return ""
		}
	} else {
		done := r.startFetchLocked(repo)
		r.mu.Unlock()
		r.runFetch(repo, done)
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.fetchFailure[repo].message
}

// startFetchLocked marks a fetch of repo as running and returns the channel
// runFetch closes when it ends; r.mu is held.
func (r *Registry) startFetchLocked(repo string) chan struct{} {
	done := make(chan struct{})
	r.gitFetching[repo] = done
	r.fetches.Add(1)
	return done
}

// runFetch runs the fetch startFetchLocked marked and records its result.
func (r *Registry) runFetch(repo string, done chan struct{}) {
	defer r.fetches.Done()
	// The configured URL, not the one insteadOf rewrites to: a GitHub
	// origin reached through a mirror is still the user's GitHub repo.
	// Another host may ask for credentials fh can't give, so it is left
	// alone.
	if _, ok := gitremote.ParseGitHub(worktree.ConfiguredOrigin(repo)); !ok {
		r.mu.Lock()
		delete(r.gitFetching, repo)
		close(done)
		r.mu.Unlock()
		return
	}
	r.mu.Lock()
	before := r.beforeFetch
	r.mu.Unlock()
	if before != nil {
		before(repo)
	}
	goodAt := worktree.LastFetch(repo)
	err := worktree.Fetch(r.ctx, repo)
	r.mu.Lock()
	// The flag drops before the Project is read again, so a reader that
	// sees this fetch's result can count on the next tick fetching. A
	// FetchNow waiting on done reads the result under this same lock.
	delete(r.gitFetching, repo)
	close(done)
	if r.ctx.Err() != nil {
		r.mu.Unlock()
		return // fh is stopping: the fetch was cut short, not failed
	}
	if err != nil {
		if prev, ok := r.fetchFailure[repo]; ok {
			goodAt = prev.goodAt // FETCH_HEAD is still empty from that failure
		}
		r.fetchFailure[repo] = fetchFailure{message: err.Error(), goodAt: goodAt}
		delete(r.fetchedOK, repo)
	} else {
		delete(r.fetchFailure, repo)
		r.fetchedOK[repo] = time.Now()
	}
	r.mu.Unlock()
	r.reread(repo)
}

// reread reads the Project at repo from git again and tells onChange if it
// changed, for new refs after a fetch.
func (r *Registry) reread(repo string) {
	r.change.Lock()
	defer r.change.Unlock()
	list := r.List()
	i := slices.IndexFunc(list, func(p Project) bool { return p.Path == repo })
	if i < 0 {
		return // removed while git fetched
	}
	fresh := r.read(repo, list[i].Settings)
	if reflect.DeepEqual(list[i], fresh) {
		return
	}
	list[i] = fresh
	_ = r.set(list, false) // returns an error only when saving
}
