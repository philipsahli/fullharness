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

// wantOneLine fails unless line has each of parts.
func wantOneLine(t *testing.T, line string, parts ...string) {
	t.Helper()
	for _, p := range parts {
		if !strings.Contains(line, p) {
			t.Errorf("log line %q: no %q", line, p)
		}
	}
}

func TestAMergeLineNamesTheProjectAndThePR(t *testing.T) {
	t.Parallel()
	logs := newRouteLog("POST /api/prs/merge")
	repo := githubRepo(t)
	newFakeGh(t, mergeIssues, []map[string]any{mergeablePR()}, true)
	opts := appOptions(t.TempDir())
	opts.Stderr = logs
	f := startFhWith(t, opts)
	c := f.authorisedClient()
	f.addProject(c, repo)

	if status, body := f.merge(c, repo, 5, greenHead); status != http.StatusOK {
		t.Fatalf("merge: status %d (%v), want 200", status, body)
	}

	wantOneLine(t, logs.next(t), "msg=action", "project="+repo, "pr=5", "status=200")
}

// The note is text the user typed: it stays out of the log.
func TestARejectLineNamesTheProjectButNotTheNote(t *testing.T) {
	t.Parallel()
	logs := newRouteLog("POST /api/autopilot/reject")
	repo := githubRepo(t)
	newFakeGh(t, triageIssues, nil, true)
	opts := appOptions(t.TempDir())
	opts.Stderr = logs
	f := startFhWith(t, opts)
	c := f.authorisedClient()
	f.addProject(c, repo)

	// #10 waits at no Stop point, so fh refuses; the line still names the
	// Project.
	f.rejectSpec(c, repo, "10", "reject-note-marker")

	line := logs.next(t)
	wantOneLine(t, line, "msg=action", "project="+repo)
	if strings.Contains(line, "reject-note-marker") {
		t.Errorf("log line %q: holds the note", line)
	}
}

func TestAMarkReadyLineNamesTheProjectAndTheIssue(t *testing.T) {
	t.Parallel()
	logs := newRouteLog("POST /api/tracker/mark-ready")
	repo := githubRepo(t)
	g := newFakeGh(t, triageIssues, nil, true)
	opts := appOptions(t.TempDir())
	opts.Stderr = logs
	f := startFhWith(t, opts)
	c := f.authorisedClient()
	f.addProject(c, repo)
	g.afterEdit(relabelled(11))

	if status, body := f.markReady(c, repo, "#11"); status != http.StatusNoContent {
		t.Fatalf("mark ready: status %d, body %v", status, body)
	}

	wantOneLine(t, logs.next(t), "msg=action", "project="+repo, `issue=#11`, "status=204")
}

// actionLog passes on fh's action lines.
type actionLog chan string

func (l actionLog) Write(p []byte) (int, error) {
	if strings.Contains(string(p), "msg=action") {
		l <- string(p)
	}
	return len(p), nil
}

// grep project=<path> fh.log lists every action on that Project.
func TestEveryActionOnAProjectNamesIt(t *testing.T) {
	t.Parallel()
	logs := make(actionLog, 64)
	repo := realPath(t, newRepo(t, t.TempDir(), "shop"))
	opts := appOptions(t.TempDir())
	opts.Stderr = logs
	f := startFhWith(t, opts)
	c := f.authorisedClient()

	f.addProject(c, repo)
	f.post(c, "/api/projects/autopilot", map[string]any{"path": repo, "on": true})
	f.post(c, "/api/projects/autopilot", map[string]any{"path": repo, "on": false})
	f.post(c, "/api/projects/remove", map[string]any{"path": repo})

	for _, route := range []string{"POST /api/projects", "POST /api/projects/autopilot", "POST /api/projects/autopilot", "POST /api/projects/remove"} {
		select {
		case line := <-logs:
			wantOneLine(t, line, `route="`+route+`"`, "project="+repo)
		case <-time.After(waitBudget):
			t.Fatalf("no action line for %s", route)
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
