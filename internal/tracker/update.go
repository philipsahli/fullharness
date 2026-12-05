package tracker

import (
	"context"
	"strconv"
	"sync"
	"time"
)

// UpdateBranch brings PR n's branch up to date with its base
// (`gh pr update-branch`, a new write of ADR-0016). gh adds a merge commit,
// GitHub's default; fh never passes --rebase. head is the PR's head commit
// before the update: until GitHub shows a new head whose checks finished,
// FetchPRs reads the PR as Updated. A gh failure comes back with gh's own
// message.
func UpdateBranch(ctx context.Context, repo string, n int, head string) error {
	if !HasGitHubRemote(repo) {
		return ErrNoWrites
	}
	if _, err := gh(ctx, repo, "pr", "update-branch", strconv.Itoa(n)); err != nil {
		return err
	}
	updates.mark(repo, n, head, time.Now())
	return nil
}

// updateSettle is how long after an update GitHub may still show the old
// head, or the new head without its checks. After it, fh reads the PR as
// gh gives it, so an update that changed nothing can't hide Update branch
// for good.
const updateSettle = 2 * time.Minute

// branchUpdate is one Update branch fh ran: the head before it, and when.
type branchUpdate struct {
	head string
	at   time.Time
}

// running: p still waits for the checks of the update. That is: GitHub
// shows the old head or no checks yet, within updateSettle, or the new
// head's checks run. A PR that is closed, merged or a Draft waits for none.
func (u branchUpdate) running(p PR, now time.Time) bool {
	if p.state() != PROpen {
		return false
	}
	settling := now.Sub(u.at) < updateSettle
	if p.HeadRefOid == u.head {
		return settling
	}
	switch p.checks() {
	case ChecksRunning:
		return true
	case "":
		return settling
	}
	return false
}

type prKey struct {
	repo string
	n    int
}

// branchUpdates are the updates whose checks fh still waits for, kept in
// memory: after a restart a PR reads as gh gives it, checks running.
type branchUpdates struct {
	mu sync.Mutex
	of map[prKey]branchUpdate
}

var updates = &branchUpdates{of: map[prKey]branchUpdate{}}

func (b *branchUpdates) mark(repo string, n int, head string, now time.Time) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.of[prKey{repo, n}] = branchUpdate{head: head, at: now}
}

// stamp sets Updated on the prs of repo that still wait for an update's
// checks, and forgets the updates that are over.
func (b *branchUpdates) stamp(repo string, prs []PR, now time.Time) {
	b.mu.Lock()
	defer b.mu.Unlock()
	for i := range prs {
		k := prKey{repo, prs[i].Number}
		u, ok := b.of[k]
		if !ok {
			continue
		}
		if prs[i].Updated = u.running(prs[i], now); !prs[i].Updated {
			delete(b.of, k)
		}
	}
}
