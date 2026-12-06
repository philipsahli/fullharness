package app_test

import (
	"net/http"
	"sync"
	"testing"
	"time"
)

// waitCalls waits until the fake gh's call log shows want calls. gh runs in
// its own process, so the log is the only place a started call shows.
func waitCalls(t *testing.T, what string, calls func() int, want int) {
	t.Helper()
	deadline := time.Now().Add(waitBudget)
	for calls() < want {
		if time.Now().After(deadline) {
			t.Fatalf("%s: %d calls, want %d", what, calls(), want)
		}
		time.Sleep(10 * time.Millisecond) //nolint:forbidigo // polling the fake's call log; gh runs in its own process
	}
}

func TestAReaderThatArrivesDuringABoardRefreshSharesItsGhRead(t *testing.T) {
	t.Parallel()
	repo := githubRepo(t)
	g := newFakeGh(t, loginIssues, nil, true)
	f := startFh(t, t.TempDir())
	t.Cleanup(g.release) // registered after fh, so a failed test doesn't leave fh's stop waiting for gh
	c := f.authorisedClient()
	f.addProject(c, repo)
	f.board(c, repo)
	if n := g.graphqlCalls(); n != 1 {
		t.Fatalf("gh GraphQL calls = %d after the first read, want 1", n)
	}

	g.hold()
	var wg sync.WaitGroup
	wg.Go(func() {
		if _, err := f.tryBoard(c, repo, true); err != nil {
			t.Error(err)
		}
	})
	// The Refresh is now inside its gh read: `pr list` is counted, then held.
	waitCalls(t, "the Refresh's pr list", g.prListCalls, 2)
	wg.Go(func() {
		if _, err := f.tryBoard(c, repo, false); err != nil {
			t.Error(err)
		}
	})
	// The Worktrees' PR read; the request itself doesn't wait for gh.
	if status, body := f.post(c, "/api/projects/refresh", nil); status != http.StatusNoContent {
		t.Fatalf("refresh: status %d (%v)", status, body)
	}
	g.release()
	wg.Wait()

	f.board(c, repo)
	if n := g.graphqlCalls(); n != 2 {
		t.Errorf("gh GraphQL calls = %d after one Refresh with a reader beside it, want 2", n)
	}
	if n := g.prListCalls(); n != 2 {
		t.Errorf("pr list calls = %d after one Refresh with a reader beside it, want 2", n)
	}
}

func TestEachBoardRefreshMakesOneGhReadWhileOtherTabsReadTheBoard(t *testing.T) {
	t.Parallel()
	repo := githubRepo(t)
	g := newFakeGh(t, loginIssues, nil, true)
	f := startFh(t, t.TempDir())
	c := f.authorisedClient()
	f.addProject(c, repo)
	f.board(c, repo)

	// Other tabs read the board all the while, so some of them arrive
	// between a Refresh's steps (#257).
	stop := make(chan struct{})
	var readers sync.WaitGroup
	for range 4 {
		readers.Go(func() {
			for {
				select {
				case <-stop:
					return
				default:
					if _, err := f.tryBoard(c, repo, false); err != nil {
						t.Error(err)
						return
					}
				}
			}
		})
	}
	const refreshes = 10
	for range refreshes {
		boardRefresh(t, f, c, repo)
	}
	close(stop)
	readers.Wait()

	if n := g.graphqlCalls(); n != 1+refreshes {
		t.Errorf("gh GraphQL calls = %d after the first read and %d Refreshes, want %d", n, refreshes, 1+refreshes)
	}
	if n := g.prListCalls(); n != 1+refreshes {
		t.Errorf("pr list calls = %d after the first read and %d Refreshes, want %d", n, refreshes, 1+refreshes)
	}
}
