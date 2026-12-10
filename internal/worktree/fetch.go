package worktree

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"syscall"
	"time"

	"github.com/philipsahli/fullharness/internal/proc"
)

// FetchTimeout bounds one `git fetch`, so a hung network call doesn't hold
// the Project's next fetch forever.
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
// origin/* refs: local branches stay as they are. It gives up after
// FetchTimeout. A failed fetch leaves the refs as they were and returns
// git's own message.
//
// Nobody watches a background fetch, so it must not ask for anything; a
// question fails the fetch instead:
//   - git asks no username or password: GIT_TERMINAL_PROMPT=0, and
//     GIT_ASKPASS=true answers an empty one (a credential helper still
//     answers first).
//   - ssh shows no askpass window: SSH_ASKPASS_REQUIRE=never (OpenSSH 8.4+).
//   - Neither can read the terminal fh runs in: git runs in a new session,
//     with no controlling terminal, which also stops an older ssh or a
//     wrapper from asking for a passphrase or a host key.
//   - ssh itself runs with -o BatchMode=yes, but only when the user set no
//     ssh command (GIT_SSH_COMMAND, GIT_SSH, core.sshCommand): theirs may
//     be a wrapper or plink that rejects -o, and GIT_SSH takes no options
//     at all, so it runs as they wrote it, under the rules above.
func Fetch(ctx context.Context, repo string) error {
	ctx, cancel := context.WithTimeout(ctx, FetchTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, "git", "fetch", "--prune", "--quiet", "origin")
	cmd.Dir = repo
	cmd.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0", "GIT_ASKPASS=true", "SSH_ASKPASS_REQUIRE=never")
	if !ownSSHCommand(repo) {
		cmd.Env = append(cmd.Env, "GIT_SSH_COMMAND=ssh -o BatchMode=yes")
	}
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	// The timeout ends ssh too: it is in git's process group, which the new
	// session made, and would otherwise outlive git.
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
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

// ownSSHCommand reports whether the user chose how git runs ssh in repo.
func ownSSHCommand(repo string) bool {
	if os.Getenv("GIT_SSH_COMMAND") != "" || os.Getenv("GIT_SSH") != "" {
		return true
	}
	out, err := run(repo, "config", "--get", "core.sshCommand")
	return err == nil && strings.TrimSpace(string(out)) != "" // exit 1: not set
}
