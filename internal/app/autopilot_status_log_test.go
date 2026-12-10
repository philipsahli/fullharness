package app_test

import (
	"slices"
	"strings"
	"testing"
)

// fh.log follows Autopilot (#661): one "autopilot status" line each time a
// Feature's Autopilot status changes, so a reader can tell what Autopilot
// found without the UI, also after a restart.

const statusLine = "autopilot status"

// nextStatus waits for the next "autopilot status" line of Feature id with
// the Autopilot status kind, or of any kind for "".
func nextStatus(t *testing.T, logs *logSink, id, kind string) string {
	t.Helper()
	for {
		line := logs.next(t, statusLine)
		if strings.Contains(line, " feature="+id+" kind="+kind) && (kind == "" || strings.Contains(line, " kind="+kind+" ")) {
			return line
		}
	}
}

// statusLines are the "autopilot status" lines of Feature id logged so far.
func statusLines(logs *logSink, id string) []string {
	var out []string
	for _, line := range strings.Split(logs.all(), "\n") {
		if strings.Contains(line, `msg="`+statusLine+`"`) && strings.Contains(line, " feature="+id+" ") {
			out = append(out, line)
		}
	}
	return out
}

// Search goes idle (busy with login) → running → waiting: three lines. A
// tool call in its turn changes the status the UI shows, not the one the
// log follows, and a later look at the Project changes nothing for search:
// no more lines.
func TestAFeatureLogsOneLinePerAutopilotStatusChange(t *testing.T) {
	t.Parallel()
	const secondGate = "fh-test-gate-2"
	logs := newLogSink()
	opts := autopilotOptions(t, t.TempDir(), script{"default": []any{
		map[string]any{"waitFile": worktreeGate},
		map[string]any{"tool": map[string]any{"id": "t1", "title": "Edit web/src/Board.tsx", "kind": "edit", "status": "in_progress"}},
		map[string]any{"waitFile": secondGate},
		map[string]any{"say": "Which labels?"},
	}}, verdicts(t, "done", "asking"))
	opts.Stderr = logs
	f := startFhWith(t, opts)
	c := f.authorisedClient()
	repo := realPath(t, newRepo(t, t.TempDir(), "shop"))
	scratch(t, repo, "login/spec.md", nowSpec("Login"))
	scratch(t, repo, "login/issues/01-form.md", ticket("01", "Login form", "ready-for-agent", "None"))
	scratch(t, repo, "search/spec.md", "# Search\n\n**Roadmap:** next\n")
	scratch(t, repo, "search/issues/01-box.md", ticket("01", "Search box", "ready-for-agent", "None"))
	scratch(t, repo, "billing/spec.md", "# Billing\n\n**Roadmap:** next\n")
	f.addProject(c, repo)
	tab := f.connectTab(c)
	f.setAutopilot(c, repo, true)

	// Login's turn holds the Project; search comes into Now behind it.
	login := f.waitAutopilotSessions(c, 1)[0]
	wantIn(t, nextStatus(t, logs, "login", "running"), "level=INFO", "project="+repo, "skill=implement", "ticket=01")
	scratch(t, repo, "search/spec.md", nowSpec("Search"))
	wantIn(t, nextStatus(t, logs, "search", "idle"), "reason=project-busy", "features=login")

	openWorktreeGate(t, login)
	writeFile(t, login["worktree"].(string)+"/"+secondGate, "")
	wantIn(t, nextStatus(t, logs, "search", "running"), "skill=implement", "ticket=01", "session=")

	var search map[string]any
	for _, s := range f.waitAutopilotSessions(c, 2) {
		if s["id"] != login["id"] {
			search = s
		}
	}
	openWorktreeGate(t, search)
	waitTool(t, tab, "search", "Edit web/src/Board.tsx")
	writeFile(t, search["worktree"].(string)+"/"+secondGate, "")
	wantIn(t, nextStatus(t, logs, "search", "waiting"), "skill=implement", "ticket=01", "reason=asking")

	// Billing comes into Now: a later look, which changes nothing for search.
	scratch(t, repo, "billing/spec.md", nowSpec("Billing"))
	nextStatus(t, logs, "billing", "")
	// Between login handing the Project on and the runner starting search,
	// search can be idle with nothing to start for a moment: a real status
	// that the UI shows too, so its line is allowed, once.
	var kinds []string
	for _, line := range statusLines(logs, "search") {
		kind := strings.Fields(line[strings.Index(line, " kind=")+len(" kind="):])[0]
		if kind == "idle" {
			kind += " " + strings.Fields(line[strings.Index(line, " reason=")+len(" reason="):])[0]
		}
		kinds = append(kinds, kind)
	}
	want := []string{"idle project-busy", "running", "waiting"}
	if len(kinds) == 4 && kinds[1] == "idle nothing-to-start" {
		kinds = slices.Delete(kinds, 1, 2)
	}
	if !slices.Equal(kinds, want) {
		t.Errorf("search's status lines are %q, want %q", kinds, want)
	}
	if strings.Contains(logs.all(), "Board.tsx") {
		t.Error("fh.log names a tool call's file (ADR 0022)")
	}
}

// specsInNow is a repo with two Specs in Now, login and search, both
// waiting for Approve spec, and billing in Next.
func specsInNow(t *testing.T) string {
	t.Helper()
	repo := realPath(t, newRepo(t, t.TempDir(), "shop"))
	scratch(t, repo, "login/spec.md", nowSpec("Login"))
	scratch(t, repo, "search/spec.md", nowSpec("Search"))
	scratch(t, repo, "billing/spec.md", "# Billing\n\n**Roadmap:** next\n")
	return repo
}

// After a restart fh.log says what Autopilot found: one line for each
// Feature in Now, none for a Feature outside Now.
func TestAfterARestartEachFeatureInNowHasOneStatusLine(t *testing.T) {
	t.Parallel()
	opts := autopilotOptions(t, t.TempDir(), script{"default": []any{map[string]any{"say": "ok"}}}, verdicts(t, "asking"))
	opts.Stderr = newLogSink()
	f := startFhWith(t, opts)
	c := f.authorisedClient()
	repo := specsInNow(t)
	f.addProject(c, repo)
	f.setAutopilot(c, repo, true)
	nextStatus(t, opts.Stderr.(*logSink), "login", "waiting")
	f.stop()

	logs := newLogSink()
	opts.Stderr = logs
	f = startFhWith(t, opts)
	wantIn(t, nextStatus(t, logs, "login", "waiting"), "project="+repo, "reason=spec-approval")
	wantIn(t, nextStatus(t, logs, "search", "waiting"), "project="+repo, "reason=spec-approval")
	f.stop() // waits for the statuses' goroutine, so every line is written

	for _, id := range []string{"login", "search"} {
		if got := statusLines(logs, id); len(got) != 1 {
			t.Errorf("%s has %d status lines after the restart, want 1:\n%s", id, len(got), strings.Join(got, "\n"))
		}
	}
	if got := statusLines(logs, "billing"); len(got) != 0 {
		t.Errorf("billing, outside Now, has status lines:\n%s", strings.Join(got, "\n"))
	}
}

// A Project that turns Autopilot off gets no line for it; turned on again,
// each Feature in Now logs its status again.
func TestAutopilotOffLogsNothingAndOnAgainLogsEachFeature(t *testing.T) {
	t.Parallel()
	logs := newLogSink()
	opts := autopilotOptions(t, t.TempDir(), script{"default": []any{map[string]any{"say": "ok"}}}, verdicts(t, "asking"))
	opts.Stderr = logs
	f := startFhWith(t, opts)
	c := f.authorisedClient()
	repo := specsInNow(t)
	f.addProject(c, repo)
	tab := f.connectTab(c)
	f.setAutopilot(c, repo, true)
	nextStatus(t, logs, "login", "waiting")
	waitStatus(t, tab, "login", "waiting") // past the off status from before the switch

	f.setAutopilot(c, repo, false)
	waitStatus(t, tab, "login", "off")
	f.setAutopilot(c, repo, true)
	nextStatus(t, logs, "login", "waiting")
	f.stop()

	if got := statusLines(logs, "login"); len(got) != 2 {
		t.Errorf("login has %d status lines, want 2 (Autopilot on, on again):\n%s", len(got), strings.Join(got, "\n"))
	}
	if strings.Contains(logs.all(), " kind=off") {
		t.Errorf("fh.log has an off status line:\n%s", logs.all())
	}
}
