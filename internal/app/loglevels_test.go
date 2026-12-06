package app_test

import (
	"net/http"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestAnAgentThatFailsToStartIsAnErrorLineThatNamesTheSession(t *testing.T) {
	t.Parallel()
	f, logs := startLoggedAgent(t, script{"initAuthError": true}, false)
	_, tab, id, _ := newSessionIn(t, f, "go")
	waitState(t, tab, id, "exited")

	wantIn(t, logs.next(t, "agent start failed"), "level=ERROR", "session="+id, "step=")
}

func TestAFailedAutopilotStartIsAnErrorLineThatNamesTheProject(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	writeConfig(t, dir, "[agents.claude]\ncommand = [\""+filepath.Join(dir, "no-such-agent")+"\"]\n")
	logs := newLogSink()
	opts := appOptions(dir)
	opts.AutopilotInterval, opts.Stderr = 50*time.Millisecond, logs
	f := startFhWith(t, opts)
	c := f.authorisedClient()
	repo := twoTicketRepo(t)
	f.addProject(c, repo)

	f.setAutopilot(c, repo, true)

	wantIn(t, logs.next(t, "autopilot start failed"), "level=ERROR", "project="+repo, "err=")
}

func TestAFailedUpdateCheckIsAWarnLineBecauseFhChecksAgain(t *testing.T) {
	t.Parallel()
	releases := newFakeReleases(t, rels("v0.4.0"))
	releases.mu.Lock()
	releases.status = http.StatusInternalServerError
	releases.mu.Unlock()
	logs := newLogSink()
	opts, _ := updateOptions(t.TempDir(), "v0.3.0", releases)
	opts.Stderr = logs
	startFhWith(t, opts)

	wantIn(t, logs.next(t, "update check failed"), "level=WARN")
}

func TestTheStartLineSaysWhichBuildOfFhRuns(t *testing.T) {
	t.Parallel()
	logs := newLogSink()
	opts := appOptions(t.TempDir())
	opts.Stderr, opts.Version = logs, "0.4.0"
	startFhWith(t, opts)

	wantIn(t, logs.next(t, "fh started"), "version=0.4.0", "commit=", "os="+runtime.GOOS, "arch="+runtime.GOARCH, "build=cli", "port=", "dir=", "dev=")
}

func TestClosingASessionOrCancellingATurnIsNoErrorLine(t *testing.T) {
	t.Parallel()
	f, logs := startLoggedAgent(t, script{"default": []any{map[string]any{"waitCancel": true}}}, true)
	c, tab, id, _ := newSessionIn(t, f, "long")
	waitState(t, tab, id, "working")
	if status, _ := f.post(c, "/api/sessions/"+id+"/cancel", nil); status != http.StatusAccepted {
		t.Fatalf("cancel: status %d, want 202", status)
	}
	logs.next(t, "turn ended")
	f.post(c, "/api/sessions/"+id+"/prompt", map[string]string{"text": "long again"})
	logs.next(t, "turn started")

	// Closing it mid-turn stops the Agent, which fails the running prompt.
	if status, _ := f.post(c, "/api/sessions/"+id+"/close", map[string]any{"confirm": true}); status != http.StatusNoContent {
		t.Fatalf("close: status %d, want 204", status)
	}
	f.stop() // waits for the Session's goroutines, so every line is written

	for _, line := range strings.Split(logs.all(), "\n") {
		if strings.Contains(line, "level=ERROR") || strings.Contains(line, "level=WARN") {
			t.Errorf("a cancel and a close are no failures, but the log has: %s", line)
		}
	}
}
