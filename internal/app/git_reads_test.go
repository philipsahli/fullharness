package app_test

import (
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// fh keeps a few answers git derives from a repo's refs and config between
// refreshes (internal/gitcache). These tests change those files between two
// refreshes and check that the next refresh shows the change, as it did
// when every refresh asked git.

// refreshed refreshes and returns repo's Project from the new snapshot.
func (f *fh) refreshed(c *http.Client, repo string) map[string]any {
	f.t.Helper()
	if status, _ := f.post(c, "/api/projects/refresh", nil); status != http.StatusNoContent {
		f.t.Fatalf("refresh: status %d", status)
	}
	for _, p := range projects(f.t, f.state(c)) {
		if p["path"] == repo {
			return p
		}
	}
	f.t.Fatalf("%s not in snapshot", repo)
	return nil
}

func TestTheBaseFollowsEveryChangeToTheDefaultBranch(t *testing.T) {
	t.Parallel()
	for _, format := range []string{"files", "reftable"} {
		t.Run(format, func(t *testing.T) {
			t.Parallel()
			f := startFh(t, t.TempDir())
			c := f.authorisedClient()
			repo := realPath(t, t.TempDir())
			if format == "reftable" {
				git(t, repo, "init", "-q", "-b", "main", "--ref-format=reftable")
			} else {
				git(t, repo, "init", "-q", "-b", "main")
			}
			commitFile(t, repo, "README.md", "hello\n")
			head := git(t, repo, "rev-parse", "HEAD")
			base := func() any { return worktreeAt(t, f.refreshed(c, repo), repo)["base"] }

			if got := worktreeAt(t, f.addProject(c, repo), repo)["base"]; got != "main" {
				t.Fatalf("base = %v, want main", got)
			}
			steps := []struct {
				what string
				git  []string
				want string
			}{
				{"origin/main appears", []string{"update-ref", "refs/remotes/origin/main", head}, "origin/main"},
				{"origin/trunk appears", []string{"update-ref", "refs/remotes/origin/trunk", head}, "origin/main"},
				{"origin/HEAD points at trunk", []string{"symbolic-ref", "refs/remotes/origin/HEAD", "refs/remotes/origin/trunk"}, "origin/trunk"},
				{"origin/trunk goes while origin/HEAD points at it", []string{"update-ref", "-d", "refs/remotes/origin/trunk"}, "origin/main"},
				{"origin/trunk comes back", []string{"update-ref", "refs/remotes/origin/trunk", head}, "origin/trunk"},
				{"refs are packed", []string{"pack-refs", "--all"}, "origin/trunk"},
				{"packed origin/trunk goes", []string{"update-ref", "-d", "refs/remotes/origin/trunk"}, "origin/main"},
				{"origin/trunk comes back loose", []string{"update-ref", "refs/remotes/origin/trunk", head}, "origin/trunk"},
				{"origin/HEAD goes", []string{"symbolic-ref", "--delete", "refs/remotes/origin/HEAD"}, "origin/main"},
				{"origin/main goes", []string{"update-ref", "-d", "refs/remotes/origin/main"}, "main"},
				{"main is renamed", []string{"branch", "-m", "main", "master"}, "master"},
			}
			for _, s := range steps {
				git(t, repo, s.git...)
				if got := base(); got != s.want {
					t.Fatalf("after %s: base = %v, want %s", s.what, got, s.want)
				}
			}
		})
	}
}

func TestTheProjectLinkFollowsOrigin(t *testing.T) {
	t.Parallel()
	f := startFh(t, t.TempDir())
	c := f.authorisedClient()
	repo := realPath(t, newRepo(t, t.TempDir(), "shop"))

	if got := f.addProject(c, repo)["url"]; got != nil {
		t.Fatalf("url = %v, want none without origin", got)
	}
	git(t, repo, "remote", "add", "origin", "git@github.com:someone/shop.git")
	if got := f.refreshed(c, repo)["url"]; got != "https://github.com/someone/shop" {
		t.Errorf("after remote add: url = %v", got)
	}
	git(t, repo, "remote", "set-url", "origin", "git@github.com:someone/store.git")
	if got := f.refreshed(c, repo)["url"]; got != "https://github.com/someone/store" {
		t.Errorf("after set-url: url = %v", got)
	}
	git(t, repo, "remote", "remove", "origin")
	if got := f.refreshed(c, repo)["url"]; got != nil {
		t.Errorf("after remote remove: url = %v, want none", got)
	}
}

// A git call that fails is not kept as an empty answer: the next refresh
// asks git again (#404).
func TestTheProjectLinkShowsAfterAFailedGitCall(t *testing.T) {
	t.Parallel()
	f := startFh(t, t.TempDir())
	c := f.authorisedClient()
	repo := realPath(t, newRepo(t, t.TempDir(), "shop"))
	f.addProject(c, repo)

	git(t, repo, "remote", "add", "origin", "git@github.com:someone/shop.git")
	// git refuses a repo whose HEAD isn't a ref, so every git call in it
	// fails until HEAD is put back. HEAD is not one of the files that
	// tell fh to ask again, so only a kept failure would hide the URL.
	head := filepath.Join(repo, ".git", "HEAD")
	good, err := os.ReadFile(head)
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, head, "not a ref\n")
	f.post(c, "/api/projects/refresh", nil) // fails or not; only the next refresh counts
	writeFile(t, head, string(good))

	if got := f.refreshed(c, repo)["url"]; got != "https://github.com/someone/shop" {
		t.Errorf("after a failed git call: url = %v, want https://github.com/someone/shop", got)
	}
}

func TestImplementingFollowsTheTicketBranchAndTheBase(t *testing.T) {
	t.Parallel()
	f := startFh(t, t.TempDir())
	c := f.authorisedClient()
	repo := localBoardRepo(t) // branch 1-csv-export is one commit ahead of main
	f.addProject(c, repo)
	implementing := func() bool {
		export := featureByID(t, f.board(c, repo), "export")
		return ticketByNumber(t, export, "01")["stage"] == "implementing"
	}

	if !implementing() {
		t.Fatal("ticket 01 isn't Implementing with its branch ahead of main")
	}
	steps := []struct {
		what string
		git  [][]string
		want bool
	}{
		{"main took the branch", [][]string{{"merge", "-q", "--ff-only", "1-csv-export"}}, false},
		{"the branch has a new commit", [][]string{
			{"checkout", "-q", "1-csv-export"},
			{"commit", "-q", "--allow-empty", "-m", "more"},
			{"checkout", "-q", "main"},
		}, true},
		{"refs are packed", [][]string{{"pack-refs", "--all"}}, true},
		{"the packed branch moves back to main", [][]string{{"update-ref", "refs/heads/1-csv-export", "main"}}, false},
		{"the branch gets a commit again", [][]string{
			{"checkout", "-q", "1-csv-export"},
			{"commit", "-q", "--allow-empty", "-m", "again"},
			{"checkout", "-q", "main"},
		}, true},
		{"the branch is deleted", [][]string{{"branch", "-q", "-D", "1-csv-export"}}, false},
	}
	for _, s := range steps {
		for _, args := range s.git {
			git(t, repo, args...)
		}
		if got := implementing(); got != s.want {
			t.Fatalf("after %s: Implementing = %v, want %v", s.what, got, s.want)
		}
	}
}

// logGitCalls puts a git first on PATH that logs each call's arguments, one
// line each, and runs the real git. It sets PATH for the whole process, so
// the test can't run in parallel; it returns the calls logged so far.
func logGitCalls(t *testing.T) func() []string {
	t.Helper()
	real, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	bin := t.TempDir()
	log := filepath.Join(bin, "calls")
	writeFile(t, filepath.Join(bin, "git"), "#!/bin/sh\necho \"$*\" >> \""+log+"\"\nexec \""+real+"\" \"$@\"\n")
	if err := os.Chmod(filepath.Join(bin, "git"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	return func() []string {
		b, _ := os.ReadFile(log) // no file yet means no calls
		return strings.Split(strings.TrimSpace(string(b)), "\n")
	}
}

// A board read checks each branch ahead for a rebase or squash merge into
// the base once per branch head and base commit: those can't change. Before
// #663 every read after a ref change (or 10 s) checked every branch again,
// which kept an idle fh with 40 branches busy.
func TestABoardReadChecksEachBranchAheadOncePerHeadAndBase(t *testing.T) {
	calls := logGitCalls(t) // sets PATH: not parallel
	f := startFh(t, t.TempDir())
	c := f.authorisedClient()
	repo := realPath(t, newRepo(t, t.TempDir(), "shop"))
	scratch(t, repo, "search/spec.md", "# Search\n")
	var heads []string
	for _, b := range []string{"1-a", "2-b", "3-c"} {
		git(t, repo, "checkout", "-q", "-b", b, "main")
		commitFile(t, repo, b+".txt", b+"\n")
		heads = append(heads, git(t, repo, "rev-parse", "HEAD"))
	}
	git(t, repo, "checkout", "-q", "main")
	f.addProject(c, repo)
	f.board(c, repo)

	// A new branch changes refs/heads, so the list of branches ahead is read
	// again; only the new branch has a head not checked yet.
	git(t, repo, "branch", "4-d", "1-a")
	git(t, repo, "checkout", "-q", "4-d")
	commitFile(t, repo, "4-d.txt", "4-d\n")
	git(t, repo, "checkout", "-q", "main")
	before := len(calls())
	f.board(c, repo)

	var cherries []string
	for _, call := range calls()[before:] {
		if strings.HasPrefix(call, "cherry ") {
			cherries = append(cherries, call)
		}
	}
	if len(cherries) == 0 {
		t.Fatal("the second board read checked no branch; the new branch 4-d needs one check")
	}
	for _, call := range cherries {
		for _, h := range heads {
			if strings.Contains(call, h) {
				t.Errorf("the second board read checked %s again: git %s", h[:7], call)
			}
		}
	}
}

// aheadBranches is how many branches with one commit each, next to the two
// Ticket branches, the base move test keeps ahead.
const aheadBranches = 12

// When the base moves on, as after each fetch, a board read checks only
// the base's new commits against the branches it found not merged before:
// their patch IDs, read once for all branches. Before, every branch ahead
// was checked again in full, about six git calls each (#663 review: 227
// calls for 40 branches every 5 minutes). A branch squash- or
// rebase-merged in the new commits still reads merged.
func TestABaseMoveChecksOnlyTheNewBaseCommits(t *testing.T) {
	calls := logGitCalls(t) // sets PATH: not parallel
	f := startFh(t, t.TempDir())
	c := f.authorisedClient()
	repo := realPath(t, newRepo(t, t.TempDir(), "shop"))
	scratch(t, repo, "login/spec.md", nowSpec("Login"))
	scratch(t, repo, "login/issues/01-form.md", ticket("01", "Login form", "ready-for-agent", "None"))
	scratch(t, repo, "login/issues/02-list.md", ticket("02", "Login list", "ready-for-agent", "None"))
	for _, b := range []string{"01-form", "02-list"} {
		git(t, repo, "checkout", "-q", "-b", b, "main")
		commitFile(t, repo, b+"-1.txt", "1\n")
		commitFile(t, repo, b+"-2.txt", "2\n")
	}
	for i := range aheadBranches {
		b := fmt.Sprintf("x-%d", i)
		git(t, repo, "checkout", "-q", "-b", b, "main")
		commitFile(t, repo, b+".txt", b+"\n")
	}
	git(t, repo, "checkout", "-q", "main")
	f.addProject(c, repo)
	stages := func() (string, string) {
		login := featureByID(t, f.board(c, repo), "login")
		return ticketByNumber(t, login, "01")["stage"].(string), ticketByNumber(t, login, "02")["stage"].(string)
	}
	if a, b := stages(); a != "implementing" || b != "implementing" {
		t.Fatalf("before the merges: 01 %s, 02 %s, want both implementing", a, b)
	}
	// main moves on: 01-form squash-merged, 02-list rebase-merged, one more
	// commit of its own.
	git(t, repo, "merge", "-q", "--squash", "01-form")
	git(t, repo, "commit", "-q", "-m", "Login form (#1)")
	git(t, repo, "cherry-pick", "main..02-list")
	commitFile(t, repo, "other.txt", "main moved on\n")
	before := len(calls())

	a, b := stages()

	read := calls()[before:]
	t.Logf("git calls of the board read after the base move, %d branches ahead: %d", aheadBranches+2, len(read))
	if a != "tickets" || b != "tickets" {
		t.Errorf("after the merges: 01 %s, 02 %s, want both back at tickets", a, b)
	}
	for _, call := range read {
		if strings.HasPrefix(call, "cherry ") || strings.HasPrefix(call, "diff ") {
			t.Errorf("the read after the base move checked a branch in full: git %s", call)
		}
	}
	if len(read) >= aheadBranches {
		t.Errorf("%d git calls after the base move, want fewer than one per branch ahead (%d)", len(read), aheadBranches)
	}
}

func TestTheBoardsTrackerFollowsAGitHubRemote(t *testing.T) {
	t.Parallel()
	f := startFh(t, t.TempDir())
	c := f.authorisedClient()
	repo := realPath(t, newRepo(t, t.TempDir(), "shop"))
	f.addProject(c, repo)

	if got := f.board(c, repo)["tracker"]; got != "none" {
		t.Fatalf("tracker = %v, want none", got)
	}
	git(t, repo, "remote", "add", "upstream", "https://github.com/someone/shop.git")
	if got := f.board(c, repo)["tracker"]; got != "github" {
		t.Errorf("after adding a GitHub remote: tracker = %v, want github", got)
	}
	git(t, repo, "remote", "remove", "upstream")
	if got := f.board(c, repo)["tracker"]; got != "none" {
		t.Errorf("after removing it: tracker = %v, want none", got)
	}
}
