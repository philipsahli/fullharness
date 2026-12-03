package app_test

import (
	"net/http"
	"strings"
	"testing"
	"time"
)

// routeLog passes on fh's log lines about one route. slog writes one line
// per call. fh writes a request's line after it has answered, so a test
// waits for the line.
type routeLog struct {
	route string
	lines chan string
}

func newRouteLog(route string) routeLog {
	return routeLog{route: route, lines: make(chan string, 64)}
}

func (l routeLog) Write(p []byte) (int, error) {
	if strings.Contains(string(p), `route="`+l.route+`"`) {
		l.lines <- string(p)
	}
	return len(p), nil
}

func (l routeLog) next(t *testing.T) string {
	t.Helper()
	select {
	case line := <-l.lines:
		return line
	case <-time.After(waitBudget):
		t.Fatalf("no log line for %s", l.route)
		return ""
	}
}

func TestAFailedMergeIsALineInTheLogWithGhsOwnError(t *testing.T) {
	t.Parallel()
	logs := newRouteLog("POST /api/prs/merge")
	repo := githubRepo(t)
	g := newFakeGh(t, mergeIssues, []map[string]any{mergeablePR()}, true)
	opts := appOptions(t.TempDir())
	opts.Stderr = logs
	f := startFhWith(t, opts)
	c := f.authorisedClient()
	f.addProject(c, repo)
	const stderr = "GraphQL: Head branch was modified. Review and try the merge again. (mergePullRequest)"
	g.failMerges(stderr)

	if status, body := f.merge(c, repo, 5, greenHead); status != http.StatusBadGateway {
		t.Fatalf("merge: status %d (%v), want 502", status, body)
	}

	line := logs.next(t)
	for _, want := range []string{"level=ERROR", "msg=action", "status=502", "ms=", "Head branch was modified"} {
		if !strings.Contains(line, want) {
			t.Errorf("log line %q: no %q", line, want)
		}
	}
}

func TestAnActionOnASessionIsALineInTheLogThatNamesTheSession(t *testing.T) {
	t.Parallel()
	logs := newRouteLog("POST /api/sessions/{id}/prompt")
	opts := appOptions(agentDir(t, script{"default": []any{map[string]any{"say": "done"}}}))
	opts.Stderr = logs
	f := startFhWith(t, opts)
	c := f.authorisedClient()
	repo := realPath(t, newRepo(t, t.TempDir(), "shop"))
	f.addProject(c, repo)
	tab := f.connectTab(c)
	id := f.startSession(c, map[string]any{"project": repo, "worktree": repo, "agent": "claude", "prompt": "first"})
	waitTurn(t, tab, id)

	f.post(c, "/api/sessions/"+id+"/prompt", map[string]string{"text": "secret prompt text"})

	line := logs.next(t)
	for _, want := range []string{"level=INFO", "msg=action", "session=" + id, "status="} {
		if !strings.Contains(line, want) {
			t.Errorf("log line %q: no %q", line, want)
		}
	}
	if strings.Contains(line, "secret prompt text") {
		t.Errorf("log line %q: holds the prompt text", line)
	}
}
