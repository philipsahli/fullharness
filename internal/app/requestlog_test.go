package app_test

import (
	"net/http"
	"strings"
	"testing"
	"time"
)

// matchLog passes on fh's log lines that hold match: the lines about one
// route (newRouteLog), or every action line (newActionLog). slog writes one line per call. fh writes a
// request's line after it has answered, so a test waits for the line.
type matchLog struct {
	match string
	lines chan string
}

func newRouteLog(route string) matchLog {
	return matchLog{match: `route="` + route + `"`, lines: make(chan string, 64)}
}

// newActionLog passes on every action line.
func newActionLog() matchLog {
	return matchLog{match: "msg=action", lines: make(chan string, 64)}
}

func (l matchLog) Write(p []byte) (int, error) {
	if strings.Contains(string(p), l.match) {
		l.lines <- string(p)
	}
	return len(p), nil
}

func (l matchLog) next(t *testing.T) string {
	t.Helper()
	select {
	case line := <-l.lines:
		return line
	case <-time.After(waitBudget):
		t.Fatalf("no log line with %s", l.match)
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

// wantInLine fails unless line has each of parts.
func wantInLine(t *testing.T, line string, parts ...string) {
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

	wantInLine(t, logs.next(t), "msg=action", "project="+repo, "pr=5", "status=200")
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
	wantInLine(t, line, "msg=action", "project="+repo)
	if strings.Contains(line, "reject-note-marker") {
		t.Errorf("log line %q: holds the note", line)
	}
}

// The note is in the request whether or not the Spec waits: an accepted
// Reject, which writes it to the Spec, logs it no more than a refused one.
func TestAnAcceptedRejectLineHoldsNoNote(t *testing.T) {
	t.Parallel()
	logs := newRouteLog("POST /api/autopilot/reject")
	opts := slowAutopilotOptions(t, script{"default": []any{map[string]any{"say": "Revised the Spec."}}}, "done")
	opts.Stderr = logs
	f := startFhWith(t, opts)
	c := f.authorisedClient()
	repo := realPath(t, newRepo(t, t.TempDir(), "shop"))
	scratch(t, repo, "search/spec.md", searchSpec)
	f.addProject(c, repo)
	f.waitApproveSpec(c, repo, "search")

	if status, body := f.rejectSpec(c, repo, "search", "reject-note-marker"); status != http.StatusNoContent {
		t.Fatalf("reject: status %d, body %v", status, body)
	}

	line := logs.next(t)
	wantInLine(t, line, "project="+repo, "status=204")
	if strings.Contains(line, "reject-note-marker") {
		t.Errorf("log line %q: holds the note", line)
	}
}

func TestACloseSpecLineNamesTheProjectAndTheSpec(t *testing.T) {
	t.Parallel()
	logs := newRouteLog("POST /api/specs/close")
	repo := githubRepo(t)
	newFakeGh(t, shippedIssues("OPEN", "CLOSED"), nil, true)
	opts := appOptions(t.TempDir())
	opts.Stderr = logs
	f := startFhWith(t, opts)
	c := f.authorisedClient()
	f.addProject(c, repo)

	if status, body := f.closeSpec(c, repo, "10"); status != http.StatusOK {
		t.Fatalf("close: status %d (%v)", status, body)
	}

	wantInLine(t, logs.next(t), "project="+repo, "issue=#10", "status=200")
}

func TestACloseTicketLineNamesTheProjectThePRAndTheTicket(t *testing.T) {
	t.Parallel()
	logs := newRouteLog("POST /api/tickets/close")
	repo := githubRepo(t)
	newFakeGh(t, shippedIssues("OPEN", "OPEN"), shippedPRs(), true)
	opts := appOptions(t.TempDir())
	opts.Stderr = logs
	f := startFhWith(t, opts)
	c := f.authorisedClient()
	f.addProject(c, repo)

	if status, body := f.closeTicket(c, repo, "10", "11"); status != http.StatusNoContent {
		t.Fatalf("close: status %d (%v)", status, body)
	}

	wantInLine(t, logs.next(t), "project="+repo, "pr=3", "issue=#11", "status=204")
}

// Also close: the merge line names the Ticket it closed too.
func TestAMergeThatClosesItsTicketNamesTheTicket(t *testing.T) {
	t.Parallel()
	logs := newRouteLog("POST /api/prs/merge")
	repo := githubRepo(t)
	newFakeGh(t, mergeIssues, []map[string]any{mergeablePR()}, true)
	opts := appOptions(t.TempDir())
	opts.Stderr = logs
	f := startFhWith(t, opts)
	c := f.authorisedClient()
	f.addProject(c, repo)

	if status, body := f.mergeAndClose(c, repo, 5, greenHead, true); status != http.StatusOK || body["closed"] != "11" {
		t.Fatalf("merge: status %d (%v), want 200 with closed 11", status, body)
	}

	wantInLine(t, logs.next(t), "project="+repo, "pr=5", "issue=#11", "status=200")
}

func TestStartingASessionNamesTheProjectAndTheNewSession(t *testing.T) {
	t.Parallel()
	logs := newRouteLog("POST /api/sessions")
	opts := appOptions(agentDir(t, script{"default": []any{map[string]any{"say": "done"}}}))
	opts.Stderr = logs
	f := startFhWith(t, opts)
	c := f.authorisedClient()
	repo := realPath(t, newRepo(t, t.TempDir(), "shop"))
	f.addProject(c, repo)

	id := f.startSession(c, map[string]any{"project": repo, "worktree": repo, "agent": "claude", "prompt": "prompt-marker"})

	line := logs.next(t)
	wantInLine(t, line, "project="+repo, "session="+id, "status=201")
	if strings.Contains(line, "prompt-marker") {
		t.Errorf("log line %q: holds the prompt", line)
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

	wantInLine(t, logs.next(t), "msg=action", "project="+repo, `issue=#11`, "status=204")
}

// grep project=<path> fh.log lists every action on that Project.
func TestEveryActionOnAProjectNamesIt(t *testing.T) {
	t.Parallel()
	logs := newActionLog()
	repo := realPath(t, newRepo(t, t.TempDir(), "shop"))
	opts := appOptions(t.TempDir())
	opts.Stderr = logs
	f := startFhWith(t, opts)
	c := f.authorisedClient()

	f.addProject(c, repo)
	f.post(c, "/api/projects/autopilot", map[string]any{"path": repo, "on": true})
	f.post(c, "/api/projects/autopilot", map[string]any{"path": repo, "on": false})
	f.post(c, "/api/projects/ui-paths", map[string]any{"path": repo, "uiPaths": []string{"web/**"}})
	f.post(c, "/api/projects/remove", map[string]any{"path": repo})

	for _, route := range []string{"POST /api/projects", "POST /api/projects/autopilot", "POST /api/projects/autopilot", "POST /api/projects/ui-paths", "POST /api/projects/remove"} {
		wantInLine(t, logs.next(t), `route="`+route+`"`, "project="+repo)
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
