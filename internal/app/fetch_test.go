package app_test

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/philipsahli/fullharness/internal/app"
)

// fh runs `git fetch --prune origin` in each GitHub Project once at start
// and then on a timer, never on a refresh (#559, ADR-0017). The tests drive
// the timer through Options.FetchTicks and see each fetch start through
// Options.BeforeFetch.

// fetchedRepo is a Project whose origin names GitHub, while git fetches it
// from a local bare repository through url.<path>.insteadOf. It returns the
// repo and the bare origin.
func fetchedRepo(t *testing.T) (repo, origin string) {
	t.Helper()
	parent := realPath(t, t.TempDir())
	seed := newRepo(t, parent, "seed")
	origin = filepath.Join(parent, "origin.git")
	git(t, parent, "clone", "-q", "--bare", seed, origin)
	repo = filepath.Join(parent, "shop")
	git(t, parent, "clone", "-q", origin, repo)
	git(t, repo, "remote", "set-url", "origin", "git@github.com:someone/shop.git")
	git(t, repo, "config", "url."+origin+".insteadOf", "git@github.com:someone/shop.git")
	return repo, origin
}

// pushToOrigin lands one more commit on origin's main, as a merge on GitHub
// would, without touching repo.
func pushToOrigin(t *testing.T, origin, name string) {
	t.Helper()
	other := filepath.Join(t.TempDir(), "other")
	git(t, filepath.Dir(other), "clone", "-q", origin, other)
	commitFile(t, other, name, "merged on GitHub\n")
	git(t, other, "push", "-q", "origin", "main")
}

// mergeOnOrigin sets origin's main to branch of the clone at dir, as a
// merge on GitHub would, and leaves the clone's origin/main where it was.
// A `git push <origin path>` from the clone doesn't: since git 2.56 a push
// to a URL that a remote of the clone resolves to (here through insteadOf)
// moves that remote's tracking refs too, so fh would see the merge before
// any fetch.
func mergeOnOrigin(t *testing.T, origin, dir, branch string) {
	t.Helper()
	git(t, origin, "fetch", "-q", dir, "+refs/heads/"+branch+":refs/heads/main")
}

// fetchCounter is an Options.BeforeFetch that counts the fetches of each
// Project and reports each start on started.
type fetchCounter struct {
	started chan string
	hold    chan struct{} // closed: fetches go on; nil: they never wait
}

func newFetchCounter() *fetchCounter { return &fetchCounter{started: make(chan string, 100)} }

func (c *fetchCounter) before(repo string) {
	c.started <- repo
	if c.hold != nil {
		<-c.hold
	}
}

// waitStart waits for the next fetch to start and returns its Project.
func (c *fetchCounter) waitStart(t *testing.T) string {
	t.Helper()
	select {
	case repo := <-c.started:
		return repo
	case <-time.After(waitBudget):
		t.Fatal("no fetch started")
		return ""
	}
}

// count is how many more fetches started; call it once fh stopped, when no
// fetch can start any more.
func (c *fetchCounter) count() int { return len(c.started) }

// startFetchingFh starts fh with the fetch timer in the test's hands.
func startFetchingFh(t *testing.T, dir string, c *fetchCounter) (*fh, chan time.Time) {
	t.Helper()
	ticks := make(chan time.Time)
	port := 0
	return startFhWith(t, app.Options{Dir: dir, Port: &port, FetchTicks: ticks, BeforeFetch: c.before}), ticks
}

// tick fires the fetch timer once; it returns when fh took the tick.
func tick(t *testing.T, ticks chan<- time.Time) {
	t.Helper()
	select {
	case ticks <- time.Now():
	case <-time.After(waitBudget):
		t.Fatal("fh never read the fetch timer")
	}
}

// waitProject polls the snapshot until ok holds for the Project at repo.
func (f *fh) waitProject(c *http.Client, repo, what string, ok func(p map[string]any) bool) map[string]any {
	f.t.Helper()
	var last map[string]any
	for deadline := time.Now().Add(waitBudget); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) { //nolint:forbidigo // polls inside a deadline loop
		for _, p := range projects(f.t, f.state(c)) {
			if p["path"] == repo {
				if last = p; ok(p) {
					return p
				}
			}
		}
	}
	f.t.Fatalf("Project %s never showed %s; last %v", repo, what, last)
	return nil
}

func mainTree(t *testing.T, p map[string]any) map[string]any {
	t.Helper()
	return worktrees(t, p)[0]
}

// withProject starts fh once to add repo and stops it, so the next fh in
// dir has the Project from its start.
func withProject(t *testing.T, repo string) string {
	t.Helper()
	dir := t.TempDir()
	first := startFh(t, dir)
	first.addProject(first.authorisedClient(), repo)
	first.stop()
	return dir
}

func TestAProjectSeesACommitOnOriginAfterTheTimersFetch(t *testing.T) {
	t.Parallel()
	repo, origin := fetchedRepo(t)
	counter := newFetchCounter()
	f, ticks := startFetchingFh(t, t.TempDir(), counter)
	c := f.authorisedClient()
	f.addProject(c, repo)

	pushToOrigin(t, origin, "merged.txt")
	tick(t, ticks)

	f.waitProject(c, repo, "one commit behind origin/main", func(p map[string]any) bool {
		return mainTree(t, p)["behind"] == float64(1)
	})
}

func TestFhFetchesAtStartAndOnItsTimerButNotOnARefresh(t *testing.T) {
	t.Parallel()
	repo, _ := fetchedRepo(t)
	dir := withProject(t, repo)
	counter := newFetchCounter()

	f, ticks := startFetchingFh(t, dir, counter)
	c := f.authorisedClient()

	if got := counter.waitStart(t); got != repo {
		t.Fatalf("fetch at start in %s, want %s", got, repo)
	}
	f.waitProject(c, repo, "a fetch time", func(p map[string]any) bool { return mainTree(t, p)["fetchedAt"] != nil })
	if status, _ := f.post(c, "/api/projects/refresh", nil); status != http.StatusNoContent {
		t.Fatalf("refresh: status %d", status)
	}
	get(t, c, f.origin()+"/api/board?project="+repo+"&refresh=1")
	tick(t, ticks)
	if got := counter.waitStart(t); got != repo {
		t.Fatalf("fetch on the timer in %s, want %s", got, repo)
	}
	f.stop()

	if n := counter.count(); n != 0 {
		t.Errorf("%d more fetches, want none: the refreshes must not fetch", n)
	}
}

func TestAFailedFetchKeepsTheRefsAndShowsGitsMessageUntilTheNextGoodOne(t *testing.T) {
	t.Parallel()
	repo, origin := fetchedRepo(t)
	counter := newFetchCounter()
	f, ticks := startFetchingFh(t, t.TempDir(), counter)
	c := f.authorisedClient()
	f.addProject(c, repo)
	tick(t, ticks)
	good := f.waitProject(c, repo, "a fetch time", func(p map[string]any) bool { return mainTree(t, p)["fetchedAt"] != nil })
	goodAt := mainTree(t, good)["fetchedAt"]
	before := git(t, repo, "rev-parse", "origin/main")
	gone := origin + ".gone"
	if err := os.Rename(origin, gone); err != nil {
		t.Fatal(err)
	}

	tick(t, ticks)

	p := f.waitProject(c, repo, "a fetch error", func(p map[string]any) bool { return p["fetchError"] != nil })
	if msg, _ := p["fetchError"].(string); !strings.Contains(msg, "does not appear to be a git repository") {
		t.Errorf("fetchError %q, want git's message", msg)
	}
	if after := git(t, repo, "rev-parse", "origin/main"); after != before {
		t.Errorf("origin/main is %s after the failed fetch, want it kept at %s", after, before)
	}
	// git empties FETCH_HEAD even when the fetch fails; the refs are still
	// those of the good fetch, and so is the time shown.
	if at := mainTree(t, p)["fetchedAt"]; at != goodAt {
		t.Errorf("fetchedAt %v after the failed fetch, want the good one's %v", at, goodAt)
	}

	if err := os.Rename(gone, origin); err != nil {
		t.Fatal(err)
	}
	tick(t, ticks)

	f.waitProject(c, repo, "no fetch error", func(p map[string]any) bool { return p["fetchError"] == nil })
}

func TestAProjectWithNoOriginIsNotFetched(t *testing.T) {
	t.Parallel()
	repo := realPath(t, newRepo(t, t.TempDir(), "shop"))
	dir := withProject(t, repo)
	counter := newFetchCounter()

	f, ticks := startFetchingFh(t, dir, counter)
	c := f.authorisedClient()
	tick(t, ticks)
	tick(t, ticks) // the first tick was handled once fh takes the second
	p := f.waitProject(c, repo, "its main tree", func(p map[string]any) bool { return len(worktrees(t, p)) > 0 })
	f.stop()

	if n := counter.count(); n != 0 {
		t.Errorf("%d fetches of a Project with no origin, want none", n)
	}
	if p["fetchError"] != nil {
		t.Errorf("fetchError %v, want none", p["fetchError"])
	}
}

// fakeSSH writes an ssh stand-in to dir that records its arguments, the
// askpass setting it got and whether it could open a terminal, to log,
// and then fails as an unreachable host would.
func fakeSSH(t *testing.T, dir, log string) string {
	t.Helper()
	path := filepath.Join(dir, "ssh")
	writeFile(t, path, `#!/bin/sh
{
  echo "args: $*"
  echo "askpass: $SSH_ASKPASS_REQUIRE"
  if (exec </dev/tty) 2>/dev/null; then echo "tty: yes"; else echo "tty: no"; fi
} >> '`+log+`'
echo "ssh: connect to host github.com port 22: refused" >&2
exit 255
`)
	if err := os.Chmod(path, 0o755); err != nil {
		t.Fatal(err)
	}
	return path
}

// sshRepo is a Project whose origin is on GitHub over SSH, with no
// insteadOf: its fetch runs ssh.
func sshRepo(t *testing.T) string {
	t.Helper()
	repo := realPath(t, newRepo(t, t.TempDir(), "shop"))
	git(t, repo, "remote", "add", "origin", "git@github.com:someone/shop.git")
	return repo
}

// fetchOnce adds repo to a fetching fh, fires the timer, waits until the
// fetch failed, and returns the fake ssh's log.
func fetchOnce(t *testing.T, repo, log string) string {
	t.Helper()
	f, ticks := startFetchingFh(t, t.TempDir(), newFetchCounter())
	c := f.authorisedClient()
	f.addProject(c, repo)
	tick(t, ticks)
	f.waitProject(c, repo, "a fetch error", func(p map[string]any) bool { return p["fetchError"] != nil })
	raw, err := os.ReadFile(log)
	if err != nil {
		t.Fatalf("ssh never ran: %v", err)
	}
	return string(raw)
}

// Not parallel: it puts the fake ssh first on PATH, which the in-process
// fh's git reads, and clears the user's GIT_SSH_COMMAND and GIT_SSH.
func TestTheFetchRunsSSHInBatchModeWithNoAskpassAndNoTerminal(t *testing.T) {
	bin := t.TempDir()
	log := filepath.Join(t.TempDir(), "ssh.log")
	fakeSSH(t, bin, log)
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	for _, k := range []string{"GIT_SSH_COMMAND", "GIT_SSH"} {
		t.Setenv(k, "") // restores the user's value when the test ends
		if err := os.Unsetenv(k); err != nil {
			t.Fatal(err)
		}
	}

	got := fetchOnce(t, sshRepo(t), log)

	for _, want := range []string{"-o BatchMode=yes", "askpass: never", "tty: no"} {
		if !strings.Contains(got, want) {
			t.Errorf("ssh ran with\n%s\nwant %q", got, want)
		}
	}
}

func TestTheFetchKeepsTheUsersOwnSSHCommandWithNoAskpassAndNoTerminal(t *testing.T) {
	t.Parallel()
	log := filepath.Join(t.TempDir(), "ssh.log")
	own := fakeSSH(t, t.TempDir(), log)
	repo := sshRepo(t)
	git(t, repo, "config", "core.sshCommand", own+" -i mykey")

	got := fetchOnce(t, repo, log)

	if !strings.Contains(got, "args: -i mykey") || strings.Contains(got, "BatchMode") {
		t.Errorf("ssh ran with\n%s\nwant the user's command as it is", got)
	}
	for _, want := range []string{"askpass: never", "tty: no"} {
		if !strings.Contains(got, want) {
			t.Errorf("ssh ran with\n%s\nwant %q", got, want)
		}
	}
}

func TestTicksWhileAFetchRunsStartNoSecondFetch(t *testing.T) {
	t.Parallel()
	repo, _ := fetchedRepo(t)
	dir := withProject(t, repo)
	counter := newFetchCounter()
	counter.hold = make(chan struct{})
	f, ticks := startFetchingFh(t, dir, counter)
	counter.waitStart(t) // the fetch at start, now held

	tick(t, ticks)
	tick(t, ticks)
	// fh reads the timer in one goroutine, so once it took this third
	// tick it has handled the two before, both while the fetch was held.
	tick(t, ticks)
	close(counter.hold)
	f.stop()

	// The third tick may be handled after the held fetch ended, and then
	// rightly starts one more; the two before it never may.
	if n := counter.count(); n > 1 {
		t.Errorf("%d more fetches started, want at most the third tick's: ticks during a fetch must start none", n)
	}
}
