package app_test

import (
	"net/http"
	"os"
	"path/filepath"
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
