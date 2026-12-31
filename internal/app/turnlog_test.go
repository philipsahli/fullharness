package app_test

import (
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"
)

// logSink keeps every line fh logs and lets a test wait for one. slog
// writes one line per call.
type logSink struct {
	mu    sync.Mutex
	seen  []string
	lines chan string
}

func newLogSink() *logSink { return &logSink{lines: make(chan string, 4096)} }

func (l *logSink) Write(p []byte) (int, error) {
	l.mu.Lock()
	l.seen = append(l.seen, string(p))
	l.mu.Unlock()
	l.lines <- string(p)
	return len(p), nil
}

// next waits for the next line with msg and returns it.
func (l *logSink) next(t *testing.T, msg string) string {
	t.Helper()
	deadline := time.After(waitBudget)
	for {
		select {
		case line := <-l.lines:
			if strings.Contains(line, `msg="`+msg+`"`) {
				return line
			}
		case <-deadline:
			t.Fatalf("no log line %q", msg)
			return ""
		}
	}
}

// all is every line logged so far.
func (l *logSink) all() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return strings.Join(l.seen, "")
}

func wantIn(t *testing.T, line string, wants ...string) {
	t.Helper()
	for _, want := range wants {
		if !strings.Contains(line, want) {
			t.Errorf("log line %q: no %q", line, want)
		}
	}
}

// startLoggedAgent starts fh with the fake agent running s and returns the
// sink its log goes to.
func startLoggedAgent(t *testing.T, s script, verbose bool) (*fh, *logSink) {
	t.Helper()
	logs := newLogSink()
	opts := appOptions(agentDir(t, s))
	opts.Stderr, opts.Verbose = logs, verbose
	return startFhWith(t, opts), logs
}

func TestATurnIsTwoLinesInTheLogWithHowItEnded(t *testing.T) {
	t.Parallel()
	f, logs := startLoggedAgent(t, script{"default": []any{map[string]any{"say": "done"}}}, false)
	_, _, id, _ := newSessionIn(t, f, "go")

	wantIn(t, logs.next(t, "turn started"), "level=INFO", "session="+id, "turn=1")
	wantIn(t, logs.next(t, "turn ended"), "level=INFO", "session="+id, "turn=1", "stop=end_turn", "ms=", "tools=0")
}

func TestACancelledTurnEndsInTheLogAsCancelled(t *testing.T) {
	t.Parallel()
	f, logs := startLoggedAgent(t, script{"default": []any{map[string]any{"waitCancel": true}}}, false)
	c, tab, id, _ := newSessionIn(t, f, "long")
	waitState(t, tab, id, "working")
	logs.next(t, "turn started")

	if status, _ := f.post(c, "/api/sessions/"+id+"/cancel", nil); status != http.StatusAccepted {
		t.Fatalf("cancel: status %d, want 202", status)
	}

	wantIn(t, logs.next(t, "turn ended"), "session="+id, "stop=cancelled")
}

func TestAPermissionRequestAndItsAnswerAreInTheLog(t *testing.T) {
	t.Parallel()
	f, logs := startLoggedAgent(t, askScript(nil), false)
	c, _, id, req := askAndWait(t, f)
	wantIn(t, logs.next(t, "permission asked"), "level=INFO", "session="+id, "kind=execute", `command="rm -rf build"`)

	if status, body := f.answer(c, req["id"].(string), "allow"); status != http.StatusNoContent {
		t.Fatalf("answer: status %d (%v), want 204", status, body)
	}

	wantIn(t, logs.next(t, "permission answered"), "level=INFO", "session="+id, "kind=execute", `command="rm -rf build"`, "outcome=allow_once")
}

// An Agent can send a patch as the command of an edit, so the request has
// the content in every field that could reach the log.
func TestAWriteRequestIsInTheLogWithItsPathAndNotItsContent(t *testing.T) {
	t.Parallel()
	f, logs := startLoggedAgent(t, script{"default": []any{map[string]any{"permission": map[string]any{
		"id": "t1", "title": "MARKER-TITLE", "kind": "edit", "path": "docs/notes.md",
		"command": "MARKER-PATCH", "text": "MARKER-TEXT", "diffOld": "MARKER-OLD\n", "diffNew": "MARKER-NEW\n",
	}}}}, true)
	c, _, id, req := askAndWait(t, f)
	wantIn(t, logs.next(t, "permission asked"), "session="+id, "kind=edit", "path=docs/notes.md")

	if status, body := f.answer(c, req["id"].(string), "allow"); status != http.StatusNoContent {
		t.Fatalf("answer: status %d (%v), want 204", status, body)
	}

	wantIn(t, logs.next(t, "permission answered"), "session="+id, "kind=edit", "path=docs/notes.md", "outcome=allow_once")
	if all := logs.all(); strings.Contains(all, "MARKER-") {
		t.Errorf("log holds the content of a Write:\n%s", all)
	}
}

func TestARequestWithoutACommandIsInTheLogWithItsPath(t *testing.T) {
	t.Parallel()
	f, logs := startLoggedAgent(t, askScript(map[string]any{"kind": "read", "command": "", "path": "/etc/hosts"}), false)
	askAndWait(t, f)

	wantIn(t, logs.next(t, "permission asked"), "kind=read", "path=/etc/hosts")
}

// The é is two bytes: the cut counts characters and never splits one.
func TestALongCommandIsCutTo200CharactersInTheLog(t *testing.T) {
	t.Parallel()
	kept := "echo " + strings.Repeat("é", 195)
	f, logs := startLoggedAgent(t, askScript(map[string]any{"command": kept + "TAIL"}), false)
	c, _, _, req := askAndWait(t, f)
	wantIn(t, logs.next(t, "permission asked"), `command="`+kept+`"`)

	if status, body := f.answer(c, req["id"].(string), "allow"); status != http.StatusNoContent {
		t.Fatalf("answer: status %d (%v), want 204", status, body)
	}

	wantIn(t, logs.next(t, "permission answered"), `command="`+kept+`"`)
}

func TestAPermissionRequestOfACancelledTurnIsAnsweredInTheLogAsCancelled(t *testing.T) {
	t.Parallel()
	f, logs := startLoggedAgent(t, askScript(nil), false)
	c, _, id, _ := askAndWait(t, f)

	if status, _ := f.post(c, "/api/sessions/"+id+"/cancel", nil); status != http.StatusAccepted {
		t.Fatalf("cancel: status %d, want 202", status)
	}

	wantIn(t, logs.next(t, "permission answered"), "session="+id, "outcome=cancelled")
}

// toolScript makes the fake agent run one tool call that ends with status.
func toolScript(status string) script {
	return script{"default": []any{
		map[string]any{"tool": map[string]any{"id": "t1", "title": "Read go.mod", "kind": "read", "status": "in_progress"}},
		map[string]any{"toolUpdate": map[string]any{"id": "t1", "status": status}},
	}}
}

func TestAToolCallIsInTheLogOnlyWithVerbose(t *testing.T) {
	t.Parallel()
	quiet, quietLogs := startLoggedAgent(t, toolScript("completed"), false)
	verbose, verboseLogs := startLoggedAgent(t, toolScript("completed"), true)
	newSessionIn(t, quiet, "go")
	_, _, id, _ := newSessionIn(t, verbose, "go")

	// The tool call's line is written before the turn's: fh handles the
	// Agent's updates in order, and the turn's end comes last.
	wantIn(t, quietLogs.next(t, "turn ended"), "tools=1")
	if all := quietLogs.all(); strings.Contains(all, `msg="tool call"`) {
		t.Errorf("log without --verbose has a tool call line:\n%s", all)
	}
	wantIn(t, verboseLogs.next(t, "tool call"), "level=DEBUG", "session="+id, "kind=read", "status=completed")
}

func TestAFailedToolCallIsInTheLogWithoutVerbose(t *testing.T) {
	t.Parallel()
	f, logs := startLoggedAgent(t, toolScript("failed"), false)
	_, _, id, _ := newSessionIn(t, f, "go")

	wantIn(t, logs.next(t, "tool call"), "level=INFO", "session="+id, "kind=read", "status=failed")
}

func TestTheLogHoldsNoPromptNoAgentTextAndNoToolCallTitle(t *testing.T) {
	t.Parallel()
	for name, verbose := range map[string]bool{"at Info": false, "with --verbose": true} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f, logs := startLoggedAgent(t, script{"default": []any{
				map[string]any{"tool": map[string]any{"id": "t1", "title": "MARKER-TITLE", "kind": "execute", "status": "completed"}},
				map[string]any{"say": "MARKER-ANSWER"},
			}}, verbose)
			newSessionIn(t, f, "MARKER-PROMPT")

			logs.next(t, "turn ended")

			if all := logs.all(); strings.Contains(all, "MARKER-") {
				t.Errorf("log holds text of the conversation:\n%s", all)
			}
		})
	}
}
