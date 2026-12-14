package tracker

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"regexp"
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

// CheckGh returns why gh can't read GitHub: ErrNoGh, a login error that
// is ErrGhLogin, or gh's own error when it failed for another reason.
// Only the active account on github.com is checked, the one gh reads
// with: another account or host that fails doesn't stop fh's reads. fh
// reads only repos with a github.com remote (HasGitHubRemote).
func CheckGh(ctx context.Context, repo string) error {
	if _, err := exec.LookPath("gh"); err != nil {
		return ErrNoGh
	}
	_, err := gh(ctx, repo, "auth", "status", "--active", "--hostname", "github.com")
	ge := (*GhError)(nil)
	if errors.As(err, &ge) && strings.Contains(ge.Stderr, "unknown flag: --active") {
		// gh before 2.57 has no --active; it checks every account.
		_, err = gh(ctx, repo, "auth", "status", "--hostname", "github.com")
	}
	if err == nil || !errors.As(err, &ge) {
		return err
	}
	if strings.Contains(ge.Stderr, "not logged in") {
		return ErrGhLogin
	}
	// gh 2.x calls every failed check but a dial timeout "the token is
	// invalid" and names a fix command, also when a proxy refused, DNS
	// failed or GitHub answered 502 (#719). Only GitHub refusing the
	// token is a login problem; for anything else gh's Error lines say
	// what happened, and the fix command doesn't fix it.
	errLines := ghErrorLines(ge.Stderr)
	if !badCredentials.MatchString(errLines) {
		return &GhError{Command: ge.Command, Stderr: errLines}
	}
	if m := fixCommand.FindStringSubmatch(ge.Stderr); m != nil {
		return loginError{fix: m[1]}
	}
	// No command to name, as for a bad GH_TOKEN: gh's words say which
	// token.
	return err
}

// badCredentials is in gh's Error line when GitHub refused the token.
var badCredentials = regexp.MustCompile(`\b401\b|Bad credentials`)

// fixCommand is the command gh names for a bad token: `gh auth refresh -h
// <host>` when the token can be refreshed, else `gh auth login -h <host>`.
var fixCommand = regexp.MustCompile(`To re-authenticate, run: (gh auth \S+(?: -h \S+)?)`)

// ghErrorLines returns the text of gh's "- Error:" lines, or all of stderr
// when it has none.
func ghErrorLines(stderr string) string {
	var lines []string
	for _, l := range strings.Split(stderr, "\n") {
		if _, e, ok := strings.Cut(l, "- Error: "); ok {
			lines = append(lines, e)
		}
	}
	if len(lines) == 0 {
		return stderr
	}
	return strings.Join(lines, "; ")
}

// loginError is ErrGhLogin with the command gh named to fix the login.
type loginError struct{ fix string }

func (e loginError) Error() string        { return "`gh`'s token is invalid: run `" + e.fix + "`" }
func (e loginError) Is(target error) bool { return target == ErrGhLogin }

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
	start := time.Now()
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
			// gh was killed before it said why. `gh auth status` prints
			// nothing until its checks end, and without a network or
			// proxy they can take longer than ghTimeout (#719).
			limit := ghTimeout
			if dl, ok := ctx.Deadline(); ok {
				limit = dl.Sub(start).Round(time.Second) // the caller's may be shorter
			}
			return nil, fmt.Errorf("gh %s: no answer in %s (network or proxy?)", args[0], limit)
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
