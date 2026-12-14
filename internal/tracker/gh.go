package tracker

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"strconv"
	"strings"
	"time"

	"github.com/philipsahli/fullharness/internal/gitcache"
	"github.com/philipsahli/fullharness/internal/proc"
)

// ghTimeout bounds one gh call, so a hung gh can't hold a board forever.
// The caller's context can end it sooner, as fh's Close does.
const ghTimeout = 30 * time.Second

// Reasons a gh read fails, each with what the user does about it.
var (
	ErrNoGh    = errors.New("`gh` not found; install the GitHub CLI: brew install gh")
	ErrGhLogin = errors.New("`gh` is not logged in: run `gh auth login`")
)

// issuesQuery pages through every issue (gh api --paginate fills
// $endCursor). 50 per page keeps GitHub's node limit with the nested
// connections.
const issuesQuery = `query($owner: String!, $repo: String!, $endCursor: String) {
  repository(owner: $owner, name: $repo) {
    issues(first: 50, after: $endCursor, states: [OPEN, CLOSED]) {
      nodes {
        number title state body
        labels(first: 20) { nodes { name } }
        parent { number }
        subIssues(first: 50) { nodes { number } }
        blockedBy(first: 20) { nodes { number state repository { nameWithOwner } } }
      }
      pageInfo { hasNextPage endCursor }
    }
  }
}`

// CheckGh returns why gh can't read GitHub: ErrNoGh, ErrGhLogin, or gh's
// own error when it failed for another reason.
func CheckGh(ctx context.Context, repo string) error {
	if _, err := exec.LookPath("gh"); err != nil {
		return ErrNoGh
	}
	_, err := gh(ctx, repo, "auth", "status")
	if err == nil {
		return nil
	}
	// Only a failure gh puts down to the login reads as "not logged in". A
	// timeout or a DNS or proxy error keeps gh's words: `gh auth login`
	// doesn't fix it (#719). gh names that command for no login and for a
	// bad token, and not for a host it couldn't reach.
	if ge := (*GhError)(nil); errors.As(err, &ge) && (strings.Contains(ge.Stderr, "not logged in") || strings.Contains(ge.Stderr, "gh auth login")) {
		return ErrGhLogin
	}
	return err
}

// Note is what the board says for a failed gh read: the error itself when
// it says what to do, else that GitHub couldn't be read and why.
func Note(err error) string {
	if errors.Is(err, ErrNoGh) || errors.Is(err, ErrGhLogin) {
		return err.Error()
	}
	return "Couldn't read GitHub: " + err.Error()
}

// FetchIssues reads every issue of the repo's GitHub repository through
// the user's gh login; gh finds the repository from the git remote.
func FetchIssues(ctx context.Context, repo string) ([]Issue, error) {
	out, err := gh(ctx, repo, "api", "graphql", "--paginate", "--slurp",
		"-F", "owner={owner}", "-F", "repo={repo}", "-f", "query="+issuesQuery)
	if err != nil {
		return nil, err
	}
	var pages []struct {
		Data struct {
			Repository struct {
				Issues struct {
					Nodes []Issue `json:"nodes"`
				} `json:"issues"`
			} `json:"repository"`
		} `json:"data"`
	}
	if err := json.Unmarshal(out, &pages); err != nil {
		return nil, fmt.Errorf("reading gh's issues: %w", err)
	}
	var issues []Issue
	for _, p := range pages {
		issues = append(issues, p.Data.Repository.Issues.Nodes...)
	}
	return issues, nil
}

// prLimit caps the PR read at the most recent PRs: enough for every open
// one, while a long-closed Ticket's old Merged PR may drop off (#127).
const prLimit = "500"

// FetchPRs reads the repository's PRs in every state, the prLimit most
// recent, with what a PRRecord needs. It marks the PRs whose branch fh
// updated as Updated until their new checks finish.
func FetchPRs(ctx context.Context, repo string) ([]PR, error) {
	out, err := gh(ctx, repo, "pr", "list", "--state", "all", "--limit", prLimit,
		"--json", "number,title,headRefName,headRefOid,body,state,isDraft,url,statusCheckRollup,mergeStateStatus")
	if err != nil {
		return nil, err
	}
	var prs []PR
	if err := json.Unmarshal(out, &prs); err != nil {
		return nil, fmt.Errorf("reading gh's PRs: %w", err)
	}
	updates.stamp(repo, prs, time.Now())
	return prs, nil
}

// FetchPRChanges reads PR n's changed files and description, which
// FetchPRs leaves out: they decide Screenshot review (ADR-0014).
func FetchPRChanges(ctx context.Context, repo string, n int) (PR, error) {
	out, err := gh(ctx, repo, "pr", "view", strconv.Itoa(n), "--json", "files,body")
	if err != nil {
		return PR{}, err
	}
	var v struct {
		Body  string `json:"body"`
		Files []struct {
			Path string `json:"path"`
		} `json:"files"`
	}
	if err := json.Unmarshal(out, &v); err != nil {
		return PR{}, fmt.Errorf("reading gh's PR #%d: %w", n, err)
	}
	p := PR{Number: n, Body: v.Body, Files: []string{}}
	for _, f := range v.Files {
		p.Files = append(p.Files, f.Path)
	}
	return p, nil
}

// Numbered is one issue or PR as GitHub's REST API answers for its number.
type Numbered struct {
	Number int    `json:"number"`
	Title  string `json:"title"`
	State  string `json:"state"` // open or closed
	URL    string `json:"html_url"`
	// PullRequest is set when the number is a PR; MergedAt is null for a
	// PR closed without merging.
	PullRequest *struct {
		MergedAt *string `json:"merged_at"`
	} `json:"pull_request"`
}

// FetchNumbered reads the issue or PR numbered n of the repo's GitHub
// repository, closed ones included (#255). The issues endpoint answers for
// PRs too, so one call covers both. ok is false when GitHub has no such
// number (404, or 410 for a deleted issue).
func FetchNumbered(ctx context.Context, repo string, n int) (Numbered, bool, error) {
	out, err := gh(ctx, repo, "api", "repos/{owner}/{repo}/issues/"+strconv.Itoa(n))
	if err != nil {
		if msg := err.Error(); strings.Contains(msg, "HTTP 404") || strings.Contains(msg, "HTTP 410") {
			return Numbered{}, false, nil
		}
		return Numbered{}, false, err
	}
	var v Numbered
	if err := json.Unmarshal(out, &v); err != nil {
		return Numbered{}, false, fmt.Errorf("reading gh's #%d: %w", n, err)
	}
	return v, true, nil
}

// GhError is gh failing with a message on stderr. Its Error names the gh
// command; Stderr is gh's own words, for a write that shows them unchanged
// (ADR-0016).
type GhError struct {
	Command string // gh's first argument, such as "pr"
	Stderr  string
}

func (e *GhError) Error() string { return "gh " + e.Command + ": " + e.Stderr }

func gh(ctx context.Context, repo string, args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, ghTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, "gh", args...)
	cmd.Dir = repo
	// proc.Run doesn't wait for a child gh started that keeps its output
	// open, whether gh exited or was killed at the timeout.
	out, stderr, err := proc.Run(cmd, "")
	if err != nil {
		if msg := strings.TrimSpace(string(stderr)); msg != "" {
			return nil, &GhError{Command: args[0], Stderr: msg}
		}
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			// gh was killed before it said why. One that can't reach
			// GitHub is: its own dial timeout is longer than ghTimeout.
			return nil, fmt.Errorf("gh %s: no answer in %s", args[0], ghTimeout)
		}
		return nil, fmt.Errorf("gh %s: %w", args[0], err)
	}
	return out, nil
}

// HasGitHubRemote reports whether one of the repo's remotes is on GitHub.
// git is asked again only when the repo's config changed. A failed git call
// shows as no GitHub remote, and the next call asks git again.
func HasGitHubRemote(repo string) bool {
	has, _ := gitcache.Get(repo, "github-remote", gitcache.ConfigFiles, func() (bool, error) {
		out, err := exec.Command("git", "-C", repo, "remote", "-v").Output()
		if err != nil {
			return false, err
		}
		return strings.Contains(string(out), "github.com"), nil
	})
	return has
}
