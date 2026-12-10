package worktree

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"time"

	"github.com/philipsahli/fullharness/internal/proc"
)

// FetchTimeout bounds one `git fetch`, so a hung network call or an SSH
// prompt that no one sees doesn't hold the Project's next fetch forever.
const FetchTimeout = time.Minute

// ConfiguredOrigin is origin's URL as written in the repo's config, before
// git applies url.<base>.insteadOf, or "" when the repo has no origin. It
// says where the user meant origin to be; Origin says where git goes.
func ConfiguredOrigin(repo string) string {
	out, err := run(repo, "config", "--get", "remote.origin.url")
	if err != nil {
		return "" // exit 1: no such key, the repo has no origin
	}
	return strings.TrimSpace(string(out))
}

// Fetch runs `git fetch --prune origin` in repo, which updates only the
// origin/* refs: local branches stay as they are. It never prompts for
// credentials and gives up after FetchTimeout. A failed fetch leaves the
// refs as they were and returns git's own message.
func Fetch(ctx context.Context, repo string) error {
	ctx, cancel := context.WithTimeout(ctx, FetchTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, "git", "fetch", "--prune", "--quiet", "origin")
	cmd.Dir = repo
	cmd.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0")
	_, stderr, err := proc.Run(cmd, "")
	switch {
	case err == nil:
		return nil
	case errors.Is(ctx.Err(), context.DeadlineExceeded):
		return fmt.Errorf("git fetch took longer than %s and was stopped", FetchTimeout)
	case strings.TrimSpace(string(stderr)) != "":
		return errors.New(strings.TrimSpace(string(stderr)))
	}
	return fmt.Errorf("git fetch: %w", err)
}
