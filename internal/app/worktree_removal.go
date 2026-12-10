package app

import (
	"log/slog"

	"github.com/philipsahli/fullharness/internal/session"
	"github.com/philipsahli/fullharness/internal/state"
	"github.com/philipsahli/fullharness/internal/worktree"
)

// worktreeRemover is the end of Remove Worktree and of Discard branch:
// both reserve the Worktree, close its confirmed Sessions and remove it
// the same way (#566, #565).
type worktreeRemover struct {
	sessions *session.Manager
	state    *state.Store
	log      *slog.Logger
	// beforeRemove is Options.BeforeWorktreeRemove; nil runs nothing.
	beforeRemove func()
}

// remove closes closing, the Sessions linked to the Worktree at path that
// the user confirmed, and removes the Worktree. The caller holds
// ReserveRemoval for path, so no Session starts in between. It first reads
// again what makes git refuse the removal (a lock, uncommitted files), so
// a refused removal leaves the Sessions open; a Session that went Starting
// or Working since the reservation refuses too (a session.BusyError).
// still, when not nil, is the caller's own condition, checked before the
// Sessions close and again right before git removes the Worktree; its
// error refuses as it is. Any other error is the refusal's message, for a
// 409.
func (r worktreeRemover) remove(repo, path string, closing []string, still func() error) error {
	if still == nil {
		still = func() error { return nil }
	}
	if err := still(); err != nil {
		return err
	}
	if err := worktree.Removable(repo, path); err != nil {
		return err
	}
	if err := r.sessions.CloseForRemoval(path, closing); err != nil {
		return err
	}
	if r.beforeRemove != nil {
		r.beforeRemove()
	}
	if err := still(); err != nil {
		return err
	}
	// Without --force: git refuses files that appeared since.
	if err := worktree.Remove(repo, path); err != nil {
		return err
	}
	if err := r.state.RemoveWorktree(path); err != nil {
		r.log.Warn("forget removed worktree", "project", repo, "path", path, "err", err)
	}
	return nil
}
