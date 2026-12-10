package app_test

import (
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// Remove Worktree in one confirm (#566, #189 brief, ADR-0017): the request
// fetches, checks merged again, and closes a linked Session that is
// Waiting, Idle or Exited in the same step. A Working or Starting Session
// refuses the removal.

// sessionWorktree starts a Session on a new branch, so fh creates the
// Worktree, waits for the Session to reach state after start (idle, or
// starting for an Agent whose start is held), and returns the Worktree and
// the Session.
func sessionWorktree(t *testing.T, f *fh, c *http.Client, repo, branch, state string) (wt, id string) {
	t.Helper()
	tab := f.connectTab(c)
	id = f.startSession(c, map[string]any{"project": repo, "branch": branch, "agent": "claude"})
	if state != "starting" {
		waitState(t, tab, id, state)
	}
	return filepath.Join(filepath.Dir(repo), filepath.Base(repo)+".worktrees", branch), id
}

// removeClosing posts a confirmed removal that names the Sessions the
// dialog showed, and returns the status and the answer.
func (f *fh) removeClosing(c *http.Client, repo, path string, sessions ...string) (int, map[string]any) {
	f.t.Helper()
	return f.post(c, "/api/worktrees/remove", map[string]any{"project": repo, "path": path, "confirm": true,
		"sessions": append([]string{}, sessions...)})
}

// sessionIDs lists the IDs of the Sessions fh has, Exited ones included.
func sessionIDs(t *testing.T, f *fh, c *http.Client) []string {
	t.Helper()
	list, _ := f.state(c)["sessions"].([]any)
	var ids []string
	for _, s := range list {
		ids = append(ids, s.(map[string]any)["id"].(string))
	}
	return ids
}

// fetchingAgentFh starts fh with the fake agent and the fetch timer in the
// test's hands; with no tick and no Project at start, only the remove
// requests fetch.
func fetchingAgentFh(t *testing.T, counter *fetchCounter) *fh {
	t.Helper()
	opts := appOptions(agentDir(t, script{}))
	opts.FetchTicks = make(chan time.Time)
	opts.BeforeFetch = counter.before
	return startFhWith(t, opts)
}

func TestAWorktreeMergedOnOriginSinceTheLastFetchIsRemovedInOneRequestThatFetchesFirst(t *testing.T) {
	t.Parallel()
	repo, origin := fetchedRepo(t)
	counter := newFetchCounter()
	f := fetchingAgentFh(t, counter)
	c := f.authorisedClient()
	f.addProject(c, repo)
	wt, id := sessionWorktree(t, f, c, repo, "done", "idle")
	commitFile(t, wt, "done.txt", "1\n")
	// Merged on GitHub: origin's main has the commit, fh's origin/main not.
	git(t, wt, "push", "-q", origin, "done:main")
	f.post(c, "/api/projects/refresh", nil)
	if w := worktreeAt(t, projects(t, f.state(c))[0], wt); w["removal"] != "its branch isn't merged into origin/main" || w["recheck"] != true {
		t.Fatalf("before the request: removal %q recheck %v, want not merged and Remove offered", w["removal"], w["recheck"])
	}

	status, body := f.removeClosing(c, repo, wt, id)

	if status != http.StatusNoContent {
		t.Fatalf("status %d %v, want 204", status, body)
	}
	if got := counter.waitStart(t); got != repo {
		t.Errorf("fetched %s, want %s", got, repo)
	}
	if _, err := os.Stat(wt); !os.IsNotExist(err) {
		t.Errorf("folder still there: %v", err)
	}
	if ids := sessionIDs(t, f, c); slices.Contains(ids, id) {
		t.Errorf("Session %s still listed, want it closed", id)
	}
}

// The dialog asks first, and that request fetches so the dialog can say
// whether the branch is merged; the confirm seconds later doesn't fetch
// again. Before, each Remove fetched twice.
func TestTheConfirmRightAfterTheDialogsFetchDoesNotFetchAgain(t *testing.T) {
	t.Parallel()
	repo, origin := fetchedRepo(t)
	counter := newFetchCounter()
	f := fetchingAgentFh(t, counter)
	c := f.authorisedClient()
	f.addProject(c, repo)
	wt, id := sessionWorktree(t, f, c, repo, "done", "idle")
	commitFile(t, wt, "done.txt", "1\n")
	git(t, wt, "push", "-q", origin, "done:main") // merged on GitHub

	status, body := f.post(c, "/api/worktrees/remove", map[string]any{"project": repo, "path": wt})
	if status != http.StatusConflict || body["confirm"] != true || body["merge"] != "merged" {
		t.Fatalf("dialog: status %d %v, want 409 asking to confirm, merged after its fetch", status, body)
	}
	counter.waitStart(t)

	status, body = f.removeClosing(c, repo, wt, id)

	if status != http.StatusNoContent {
		t.Fatalf("confirm: status %d %v, want 204", status, body)
	}
	if n := counter.count(); n != 0 {
		t.Errorf("the confirm fetched %d more times, want none right after the dialog's fetch", n)
	}
}

func TestTheUnconfirmedRemovalNamesTheSessionItWouldClose(t *testing.T) {
	t.Parallel()
	f := startFhWithAgent(t, script{})
	c := f.authorisedClient()
	repo := realPath(t, newRepo(t, t.TempDir(), "shop"))
	f.addProject(c, repo)
	wt, id := sessionWorktree(t, f, c, repo, "done", "idle")

	status, body := f.post(c, "/api/worktrees/remove", map[string]any{"project": repo, "path": wt})

	if status != http.StatusConflict || body["confirm"] != true {
		t.Fatalf("status %d %v, want 409 asking to confirm", status, body)
	}
	list, _ := body["sessions"].([]any)
	if len(list) != 1 {
		t.Fatalf("sessions %v, want the one linked Session", body["sessions"])
	}
	s := list[0].(map[string]any)
	if s["id"] != id || s["title"] != "done" || s["state"] != "idle" {
		t.Errorf("session %v, want %s titled done, idle", s, id)
	}
	if _, err := os.Stat(wt); err != nil {
		t.Errorf("unconfirmed removal touched the Worktree: %v", err)
	}
	if ids := sessionIDs(t, f, c); !slices.Contains(ids, id) {
		t.Error("unconfirmed removal closed the Session")
	}
}

func TestALinkedSessionThatIsNotBusyIsClosedWithTheRemoval(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		state  string
		script script
		prompt string
	}{
		{state: "idle", script: script{}},
		{state: "waiting", prompt: "edit", script: script{"default": []any{
			map[string]any{"permission": map[string]any{"id": "t1", "title": "Edit a.txt", "kind": "edit"}}}}},
		{state: "exited", prompt: "crash", script: script{"default": []any{map[string]any{"exit": 2}}}},
	} {
		t.Run(tc.state, func(t *testing.T) {
			t.Parallel()
			f := startFhWithAgent(t, tc.script)
			c := f.authorisedClient()
			repo := realPath(t, newRepo(t, t.TempDir(), "shop"))
			f.addProject(c, repo)
			wt, id := sessionWorktree(t, f, c, repo, "done", "idle")
			if tc.prompt != "" {
				tab := f.connectTab(c)
				f.post(c, "/api/sessions/"+id+"/prompt", map[string]string{"text": tc.prompt})
				waitState(t, tab, id, tc.state)
			}
			f.post(c, "/api/projects/refresh", nil)
			if w := worktreeAt(t, projects(t, f.state(c))[0], wt); w["recheck"] != true {
				t.Fatalf("removal %q recheck %v, want Remove offered", w["removal"], w["recheck"])
			}

			status, body := f.removeClosing(c, repo, wt, id)

			if status != http.StatusNoContent {
				t.Fatalf("status %d %v, want 204", status, body)
			}
			if _, err := os.Stat(wt); !os.IsNotExist(err) {
				t.Errorf("folder still there: %v", err)
			}
			if ids := sessionIDs(t, f, c); slices.Contains(ids, id) {
				t.Errorf("Session still listed, want it closed")
			}
		})
	}
}

func TestABusySessionRefusesTheRemovalAndNothingIsClosed(t *testing.T) {
	t.Parallel()
	for _, state := range []string{"starting", "working"} {
		t.Run(state, func(t *testing.T) {
			t.Parallel()
			gate, openGate := turnGate(t)
			hold := []any{map[string]any{"waitFile": gate}}
			s := script{"default": hold}
			if state == "starting" {
				s = script{"onStart": hold}
			}
			f := startFhWithAgent(t, s)
			t.Cleanup(openGate)
			c := f.authorisedClient()
			repo := realPath(t, newRepo(t, t.TempDir(), "shop"))
			f.addProject(c, repo)
			// The held start keeps the Session Starting; else it goes Idle.
			first := map[string]string{"starting": "starting", "working": "idle"}[state]
			wt, id := sessionWorktree(t, f, c, repo, "done", first)
			if state == "working" {
				tab := f.connectTab(c)
				f.post(c, "/api/sessions/"+id+"/prompt", map[string]string{"text": "work"})
				waitState(t, tab, id, "working")
			}
			want := fmt.Sprintf("its Session is %s; wait until it is idle", state)
			f.post(c, "/api/projects/refresh", nil)
			if w := worktreeAt(t, projects(t, f.state(c))[0], wt); w["removal"] != want || w["recheck"] == true {
				t.Errorf("removal %q recheck %v, want %q and Remove refused", w["removal"], w["recheck"], want)
			}

			status, body := f.removeClosing(c, repo, wt, id)

			if status != http.StatusConflict || body["error"] != want {
				t.Errorf("status %d %v, want 409 %q", status, body, want)
			}
			if _, err := os.Stat(wt); err != nil {
				t.Errorf("Worktree touched: %v", err)
			}
			if ids := sessionIDs(t, f, c); !slices.Contains(ids, id) {
				t.Error("the busy Session was closed")
			}
		})
	}
}

func TestASessionStartDuringTheRemovalThatClosesOneDoesNotStart(t *testing.T) {
	t.Parallel()
	reached, release := make(chan struct{}, 1), make(chan struct{})
	opts := appOptions(agentDir(t, script{}))
	opts.BeforeWorktreeRemove = func() {
		reached <- struct{}{}
		<-release
	}
	f := startFhWith(t, opts)
	c := f.authorisedClient()
	repo := realPath(t, newRepo(t, t.TempDir(), "shop"))
	f.addProject(c, repo)
	wt, id := sessionWorktree(t, f, c, repo, "done", "idle")
	removed := make(chan int, 1)
	go func() {
		status, err := rawPost(f, c, "/api/worktrees/remove",
			map[string]any{"project": repo, "path": wt, "confirm": true, "sessions": []string{id}})
		if err != nil {
			status = 0
		}
		removed <- status
	}()
	select {
	case <-reached:
	case <-time.After(waitBudget):
		t.Fatal("the removal never reached git")
	}

	// The linked Session is closed by now, so only the removal stops this.
	status, body := f.post(c, "/api/sessions", map[string]any{"project": repo, "worktree": wt, "agent": "claude"})
	close(release)

	if status != http.StatusConflict || body["error"] != "this Worktree is being removed" {
		t.Errorf("start during removal: status %d %v, want 409 saying it is being removed", status, body)
	}
	if got := <-removed; got != http.StatusNoContent {
		t.Errorf("removal: status %d, want 204", got)
	}
}

func TestABranchNotMergedAfterTheFetchRefusesAndTheSessionStaysOpen(t *testing.T) {
	t.Parallel()
	repo, _ := fetchedRepo(t)
	counter := newFetchCounter()
	f := fetchingAgentFh(t, counter)
	c := f.authorisedClient()
	f.addProject(c, repo)
	wt, id := sessionWorktree(t, f, c, repo, "wip", "idle")
	commitFile(t, wt, "wip.txt", "1\n")

	status, body := f.removeClosing(c, repo, wt, id)

	if status != http.StatusConflict || body["error"] != "its branch isn't merged into origin/main" {
		t.Errorf("status %d %v, want 409 saying the branch isn't merged", status, body)
	}
	counter.waitStart(t)
	if _, err := os.Stat(wt); err != nil {
		t.Errorf("Worktree touched: %v", err)
	}
	if ids := sessionIDs(t, f, c); !slices.Contains(ids, id) {
		t.Error("the Session was closed though nothing was removed")
	}
}

// git refuses to remove a locked Worktree without --force. The Session is
// closed only once nothing git checks stands in the way, so a refused
// removal leaves it open.
func TestALockedWorktreeRefusesTheRemovalAndTheSessionStaysOpen(t *testing.T) {
	t.Parallel()
	f := startFhWithAgent(t, script{})
	c := f.authorisedClient()
	repo := realPath(t, newRepo(t, t.TempDir(), "shop"))
	f.addProject(c, repo)
	wt, id := sessionWorktree(t, f, c, repo, "done", "idle")
	git(t, repo, "worktree", "lock", wt)

	status, body := f.removeClosing(c, repo, wt, id)

	if status != http.StatusConflict || body["error"] != "it is locked (git worktree lock); unlock it first" {
		t.Errorf("status %d %v, want 409 saying it is locked", status, body)
	}
	if ids := sessionIDs(t, f, c); !slices.Contains(ids, id) {
		t.Error("the Session was closed though nothing was removed")
	}
	if _, err := os.Stat(wt); err != nil {
		t.Errorf("Worktree touched: %v", err)
	}
}

func TestAFailedFetchInTheRemovalShowsGitsMessageAndTheRequestStillAnswers(t *testing.T) {
	t.Parallel()
	repo, origin := fetchedRepo(t)
	counter := newFetchCounter()
	f := fetchingAgentFh(t, counter)
	c := f.authorisedClient()
	f.addProject(c, repo)
	wt, _ := sessionWorktree(t, f, c, repo, "fresh", "idle") // no commits of its own
	if err := os.Rename(origin, origin+".gone"); err != nil {
		t.Fatal(err)
	}

	status, body := f.post(c, "/api/worktrees/remove", map[string]any{"project": repo, "path": wt})

	if status != http.StatusConflict || body["confirm"] != true {
		t.Fatalf("status %d %v, want 409 asking to confirm", status, body)
	}
	if msg, _ := body["fetchError"].(string); !strings.Contains(msg, "does not appear to be a git repository") {
		t.Errorf("fetchError %q, want git's message", msg)
	}
}

func TestALinkedSessionTheConfirmDidNotNameRefusesTheRemoval(t *testing.T) {
	t.Parallel()
	f := startFhWithAgent(t, script{})
	c := f.authorisedClient()
	repo := realPath(t, newRepo(t, t.TempDir(), "shop"))
	f.addProject(c, repo)
	wt, id := sessionWorktree(t, f, c, repo, "done", "idle")

	status, body := f.removeClosing(c, repo, wt) // the dialog showed no Session

	if status != http.StatusConflict || body["confirm"] != true {
		t.Errorf("status %d %v, want 409 asking to confirm again", status, body)
	}
	if ids := sessionIDs(t, f, c); !slices.Contains(ids, id) {
		t.Error("a Session the user wasn't told about was closed")
	}
	if _, err := os.Stat(wt); err != nil {
		t.Errorf("Worktree touched: %v", err)
	}
}
