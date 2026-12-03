package app_test

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/philipsahli/fullharness/internal/app"
)

// A Project's gh read is served for 50 s; for 5 min after that it is still
// served at once while one background read replaces it; older than that, a
// request waits for a new read (ADR 0015, #273). These tests age the read
// with fh's clock (Options.Now) and tell an old read from a new one by the
// Spec's title, which the test changes in the fake gh in between.

// testClock is the clock a test gives fh, so a cached read gets old the
// moment the test says so.
type testClock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *testClock) now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *testClock) advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.t = c.t.Add(d)
}

func specTitled(title string) []ghIssue {
	return []ghIssue{{Number: 1, Title: title, State: "OPEN", Labels: []string{"ready-for-agent"}}}
}

// tryBoard reads repo's board without failing the test, so a goroutine
// beside the test's own can call it.
func (f *fh) tryBoard(c *http.Client, repo string, refresh bool) (map[string]any, error) {
	u := f.origin() + "/api/board?project=" + url.QueryEscape(repo)
	if refresh {
		u += "&refresh=1"
	}
	resp, err := c.Get(u)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }() // the body is read below; a close error changes nothing
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("GET board: status %d: %s", resp.StatusCode, body)
	}
	var b map[string]any
	return b, json.Unmarshal(body, &b)
}

func specTitle(t *testing.T, board map[string]any) string {
	t.Helper()
	title, _ := featureByID(t, board, "1")["title"].(string)
	return title
}

// cachedBoard is a GitHub Project whose board was read once, with Spec #1
// titled "First read", in an fh that runs on the returned clock.
func cachedBoard(t *testing.T) (f *fh, c *http.Client, repo string, g ghFake, clock *testClock) {
	t.Helper()
	f, c, repo, g, clock = clockedBoard(t, specTitled("First read"), nil)
	if got := specTitle(t, f.board(c, repo)); got != "First read" {
		t.Fatalf("first board: Spec title = %q, want First read", got)
	}
	return f, c, repo, g, clock
}

// clockedBoard is a GitHub Project with issues and prs whose board was
// read once, in an fh that runs on the returned clock. A request that
// waits for a held gh fails after waitBudget instead of hanging.
//
// Only the test reads gh after this returns. fh's own readers wait for a
// new gh read past the cache time, so one that ran after the test moved
// the clock would make a read the test doesn't expect. The Project is
// therefore added by an fh that is stopped again: the fh under test starts
// with it, works its Autopilot statuses out once, which is the first gh
// read, and has nothing to tell it to look again: no Project changes, no
// tab is open, and its two timers are an hour apart.
func clockedBoard(t *testing.T, issues []ghIssue, prs []map[string]any) (f *fh, c *http.Client, repo string, g ghFake, clock *testClock) {
	t.Helper()
	repo = githubRepo(t)
	dir := t.TempDir()
	first := startFh(t, dir)
	first.addProject(first.authorisedClient(), repo)
	first.stop()

	g = newFakeGh(t, issues, prs, true) // after the first fh, so only the fh under test is counted
	clock = &testClock{t: time.Now()}
	port := 0
	f = startFhWith(t, app.Options{Dir: dir, Port: &port, Now: clock.now, RefreshInterval: time.Hour, AutopilotInterval: time.Hour})
	t.Cleanup(g.release) // registered after fh, so it runs before fh stops and waits for gh
	c = f.authorisedClient()
	c.Timeout = waitBudget
	waitCalls(t, "the first gh read's pr list", g.prListCalls, 1)
	f.board(c, repo)
	if n := g.graphqlCalls(); n != 1 {
		t.Fatalf("gh GraphQL calls = %d after the first read, want 1", n)
	}
	return f, c, repo, g, clock
}

// waitBoardTitle reads the board until Spec #1 has the title want: a
// background read ends without an event, so its result shows only here.
func waitBoardTitle(t *testing.T, f *fh, c *http.Client, repo, want string) {
	t.Helper()
	deadline := time.Now().Add(waitBudget)
	for {
		got := specTitle(t, f.board(c, repo))
		if got == want {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("Spec title = %q, want %q", got, want)
		}
		time.Sleep(10 * time.Millisecond) // polling the board; the background read tells no one when it ends
	}
}

func TestARecentlyExpiredGhReadIsServedAtOnceAndRefreshedOnceInTheBackground(t *testing.T) {
	t.Parallel()
	f, c, repo, g, clock := cachedBoard(t)
	g.setIssues(specTitled("Second read"))
	g.hold() // a request that waited for gh would not return

	clock.advance(60 * time.Second)
	if got := specTitle(t, f.board(c, repo)); got != "First read" {
		t.Errorf("60 s old, gh held: Spec title = %q, want the cached First read", got)
	}

	waitCalls(t, "the background read's pr list", g.prListCalls, 2)
	g.release()
	waitBoardTitle(t, f, c, repo, "Second read")
	if n := g.graphqlCalls(); n != 2 {
		t.Errorf("gh GraphQL calls = %d, want 2: the first read and one background read", n)
	}
	if n := g.prListCalls(); n != 2 {
		t.Errorf("pr list calls = %d, want 2: the first read and one background read", n)
	}
}

func TestAGhReadYoungerThanTheCacheTimeIsServedWithoutCallingGh(t *testing.T) {
	t.Parallel()
	f, c, repo, g, clock := cachedBoard(t)
	g.setIssues(specTitled("Second read"))

	clock.advance(40 * time.Second)

	if got := specTitle(t, f.board(c, repo)); got != "First read" {
		t.Errorf("40 s old: Spec title = %q, want the cached First read", got)
	}
	if n := g.graphqlCalls(); n != 1 {
		t.Errorf("gh GraphQL calls = %d, want 1: a 40 s old read needs no new one", n)
	}
}

func TestParallelRequestsOnARecentlyExpiredGhReadStartOneBackgroundRead(t *testing.T) {
	t.Parallel()
	f, c, repo, g, clock := cachedBoard(t)
	g.setIssues(specTitled("Second read"))
	g.hold() // the background read stays open while every request arrives

	clock.advance(60 * time.Second)
	var tabs sync.WaitGroup
	for range 8 {
		tabs.Go(func() {
			board, err := f.tryBoard(c, repo, false)
			if err != nil {
				t.Error(err)
				return
			}
			if got := asJSON(board["features"]); !strings.Contains(got, `"title":"First read"`) {
				t.Errorf("60 s old, gh held: features = %s, want the cached First read", got)
			}
		})
	}
	tabs.Wait()

	waitCalls(t, "the background read's pr list", g.prListCalls, 2)
	g.release()
	waitBoardTitle(t, f, c, repo, "Second read")
	if n := g.graphqlCalls(); n != 2 {
		t.Errorf("gh GraphQL calls = %d after 8 requests, want 2: the first read and one background read", n)
	}
	if n := g.prListCalls(); n != 2 {
		t.Errorf("pr list calls = %d after 8 requests, want 2: the first read and one background read", n)
	}
}

func TestAGhReadOlderThanFiveMinutesMakesTheRequestWaitForANewOne(t *testing.T) {
	t.Parallel()
	f, c, repo, g, clock := cachedBoard(t)
	g.setIssues(specTitled("Second read"))

	clock.advance(6 * time.Minute)

	if got := specTitle(t, f.board(c, repo)); got != "Second read" {
		t.Errorf("6 min old: Spec title = %q, want Second read from a new gh read", got)
	}
	if n := g.graphqlCalls(); n != 2 {
		t.Errorf("gh GraphQL calls = %d, want 2", n)
	}
}

func TestRefreshOnARecentlyExpiredGhReadWaitsForANewOne(t *testing.T) {
	t.Parallel()
	f, c, repo, g, clock := cachedBoard(t)
	g.setIssues(specTitled("Second read"))

	clock.advance(60 * time.Second)

	if got := specTitle(t, boardRefresh(t, f, c, repo)); got != "Second read" {
		t.Errorf("Refresh, 60 s old: Spec title = %q, want Second read from a new gh read", got)
	}
}

func TestATrackerWriteDuringABackgroundReadMakesTheNextReadWaitForNewData(t *testing.T) {
	t.Parallel()
	f, c, repo, g, clock := clockedBoard(t, triageIssues, nil)
	label := func() any {
		t.Helper()
		return ticketByNumber(t, featureByID(t, f.board(c, repo), "10"), "11")["label"]
	}
	if l := label(); l != "needs-info" {
		t.Fatalf("#11 label = %v before, want needs-info", l)
	}

	// A background read starts and has read the issues as they were; it is
	// held at its PRs while fh relabels #11.
	g.hold()
	clock.advance(60 * time.Second)
	if l := label(); l != "needs-info" {
		t.Fatalf("#11 label = %v from the 60 s old read, want needs-info", l)
	}
	waitCalls(t, "the background read's pr list", g.prListCalls, 2)
	g.afterEdit(relabelled(11))
	if status, body := f.markReady(c, repo, "#11"); status != http.StatusNoContent {
		t.Fatalf("mark ready: status %d, body %v", status, body)
	}
	g.release()

	// No refresh=1: the write expired the read, and the background read,
	// which is from before the write, must not bring the old label back.
	if l := label(); l != "ready-for-agent" {
		t.Errorf("#11 label = %v right after the write, want ready-for-agent", l)
	}
	if l := label(); l != "ready-for-agent" {
		t.Errorf("#11 label = %v on the read after, want ready-for-agent", l)
	}
}

func TestAFailedBackgroundReadKeepsTheOldReadUntilItIsFiveMinutesOld(t *testing.T) {
	t.Parallel()
	f, c, repo, g, clock := cachedBoard(t)
	g.failGraphql(true)

	clock.advance(60 * time.Second)
	// Each board read is answered from the old read. A third GraphQL call
	// shows the first background read ended (failed) and a board read after
	// it started the next one.
	deadline := time.Now().Add(waitBudget)
	for g.graphqlCalls() < 3 {
		if got := specTitle(t, f.board(c, repo)); got != "First read" {
			t.Fatalf("gh failing, 60 s old: Spec title = %q, want the cached First read", got)
		}
		if time.Now().After(deadline) {
			t.Fatalf("gh GraphQL calls = %d, want a second background read after the first failed", g.graphqlCalls())
		}
		time.Sleep(10 * time.Millisecond) // polling the fake's call log; gh runs in its own process
	}

	g.failGraphql(false)
	g.setIssues(specTitled("Second read"))
	clock.advance(5 * time.Minute)
	if got := specTitle(t, f.board(c, repo)); got != "Second read" {
		t.Errorf("gh works again, 6 min old: Spec title = %q, want Second read from a new gh read", got)
	}
}

// Only the board and the Roadmap show a read past the cache time. A reader
// that acts on what it reads, such as the Merge dialog or a Roadmap move,
// waits for a new one.

func TestTheMergeDialogWaitsForANewGhReadWhereTheBoardShowsTheLastOne(t *testing.T) {
	t.Parallel()
	f, c, repo, g, clock := clockedBoard(t, mergeIssues, []map[string]any{mergeablePR()})
	pushed := mergeablePR()
	pushed["headRefOid"] = "deadbee"
	g.setPRs([]map[string]any{pushed})

	clock.advance(60 * time.Second)
	status, view := f.mergeView(c, repo, 5)

	if status != http.StatusOK {
		t.Fatalf("dialog, 60 s old: status %d (%v)", status, view)
	}
	if view["head"] != "deadbee" {
		t.Errorf("dialog, 60 s old: head = %v, want deadbee from a new gh read", view["head"])
	}

	// The board, on a read as old, answers at once with gh held.
	renamed := append([]ghIssue{}, mergeIssues...)
	renamed[0].Title = "Sign in"
	g.setIssues(renamed)
	g.hold()
	clock.advance(60 * time.Second)
	title, _ := featureByID(t, f.board(c, repo), "10")["title"].(string)
	if title != "Login" {
		t.Errorf("board, 60 s old, gh held: Spec title = %q, want the cached Login", title)
	}
}

func TestARoadmapMoveReadsTheGroupAgainFromAGhReadPastTheCacheTime(t *testing.T) {
	t.Parallel()
	f, c, repo, g, clock := clockedBoard(t, roadmapIssues, nil)
	// Someone moved #10 from Next to Later on GitHub since fh read it.
	g.setIssues(regrouped(10, "later"))
	g.afterEdit(regrouped(10, "now"))

	clock.advance(60 * time.Second)
	if status, body := f.moveRoadmap(c, repo, "#10", "now"); status != http.StatusNoContent {
		t.Fatalf("move: status %d, body %v", status, body)
	}

	if e := strings.TrimSpace(g.edits()); e != "issue edit 10 --add-label roadmap:now --remove-label roadmap:later" {
		t.Errorf("gh edits = %q, want the remove of roadmap:later, the group #10 has now", e)
	}
}

// With only the tab's 60 s poll reading the board, each poll finds a 60 s
// old gh read, shows it and starts the read the next poll shows. So a poll
// shows the tracker as it was at the poll before: a change is on screen 60
// to 120 s after it was made.
func TestAPollShowsTheTrackerAsItWasAtThePollBefore(t *testing.T) {
	t.Parallel()
	f, c, repo, g, clock := cachedBoard(t)
	poll := func() string {
		t.Helper()
		return specTitle(t, f.board(c, repo))
	}

	clock.advance(30 * time.Second)
	g.setIssues(specTitled("Changed at 0:30"))
	clock.advance(30 * time.Second)
	if got := poll(); got != "First read" {
		t.Errorf("poll at 1:00: Spec title = %q, want First read", got)
	}
	// Not a poll: the background read the poll started tells no one when
	// it ends, and the next change must come after it.
	waitBoardTitle(t, f, c, repo, "Changed at 0:30")

	clock.advance(30 * time.Second)
	g.setIssues(specTitled("Changed at 1:30"))
	clock.advance(30 * time.Second)
	if got := poll(); got != "Changed at 0:30" {
		t.Errorf("poll at 2:00: Spec title = %q, want Changed at 0:30, what the poll at 1:00 read", got)
	}
	waitBoardTitle(t, f, c, repo, "Changed at 1:30")

	clock.advance(60 * time.Second)
	if got := poll(); got != "Changed at 1:30" {
		t.Errorf("poll at 3:00: Spec title = %q, want Changed at 1:30, 90 s after the change", got)
	}
}
