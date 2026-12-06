package app_test

import (
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/philipsahli/fullharness/internal/diff"
)

// newSessionIn adds a fresh repo as a Project, connects a tab and starts a
// Session in its main tree. Without a starting prompt it waits until the
// Session is Idle, ready for one. It returns the client, the tab, the
// Session ID and the repo. With a starting prompt, wait on this tab: it
// connected before the Session started, so it sees every state. A tab
// connected later gets the current state only in its snapshot, which
// connectTab drops (#151).
func newSessionIn(t *testing.T, f *fh, prompt string) (c *http.Client, tab *websocket.Conn, id, repo string) {
	t.Helper()
	c = f.authorisedClient()
	repo = realPath(t, newRepo(t, t.TempDir(), "shop"))
	f.addProject(c, repo)
	conn := f.connectTab(c)
	req := map[string]any{"project": repo, "worktree": repo, "agent": "claude"}
	if prompt != "" {
		req["prompt"] = prompt
	}
	id = f.startSession(c, req)
	if prompt == "" {
		waitState(t, conn, id, "idle")
	}
	return c, conn, id, repo
}

// A tab opens a new Session's conversation, and says it's looking, while
// the Agent is still starting. That must not lose the starting prompt.
func TestLookingAtAStartingSessionKeepsItsStartingPrompt(t *testing.T) {
	t.Parallel()
	f := startFhWithAgent(t, script{"prompts": map[string]any{"hello": []any{map[string]any{"say": "hi"}}}})
	c := f.authorisedClient()
	repo := realPath(t, newRepo(t, t.TempDir(), "shop"))
	f.addProject(c, repo)
	tab := f.connectTab(c)

	for i := range 10 {
		id := f.startSession(c, map[string]any{"project": repo, "branch": fmt.Sprintf("try-%d", i), "agent": "claude", "prompt": "hello"})
		stop := make(chan struct{})
		looked := make(chan struct{})
		go func() {
			defer close(looked)
			for {
				select {
				case <-stop:
					return
				default:
				}
				req, _ := http.NewRequest("POST", f.origin()+"/api/sessions/"+id+"/viewing",
					strings.NewReader(`{"tab": "t1", "viewing": true}`)) // a constant request always builds
				req.Header.Set("Origin", f.origin())
				if resp, err := c.Do(req); err == nil {
					_, _ = io.Copy(io.Discard, resp.Body) // drained so the connection is reused
					_ = resp.Body.Close()                 // only the timing matters here
				}
			}
		}()
		// With the prompt lost, the Session goes Idle without telling the
		// tabs, so it never shows Working.
		waitState(t, tab, id, "working")
		close(stop)
		<-looked
	}
}

func TestAgentRepliesStreamToTabsAsChunks(t *testing.T) {
	t.Parallel()
	f := startFhWithAgent(t, script{"default": []any{map[string]any{"say": "one "}, map[string]any{"say": "two"}}})
	_, tab, id, _ := newSessionIn(t, f, "go")

	var streamed []string
	for ev := nextEvent(t, tab, waitBudget); ev != nil; ev = nextEvent(t, tab, waitBudget) {
		switch ev["type"] {
		case "item":
			if it := ev["item"].(map[string]any); it["type"] == "agent" {
				streamed = append(streamed, it["text"].(string))
			}
		case "chunk":
			streamed = append(streamed, ev["text"].(string))
		case "session":
			if s := ev["session"].(map[string]any); s["id"] == id && s["state"] == "waiting" && len(streamed) > 0 {
				if got := strings.Join(streamed, ""); got != "one two" {
					t.Errorf("streamed %q, want %q", got, "one two")
				}
				return
			}
		}
	}
	t.Fatal("turn never ended")
}

func TestToolCallsShowStatusAndOutput(t *testing.T) {
	t.Parallel()
	f := startFhWithAgent(t, script{"default": []any{
		map[string]any{"tool": map[string]any{"id": "t1", "title": "Terminal", "kind": "execute", "status": "pending"}},
		map[string]any{"toolUpdate": map[string]any{"id": "t1", "title": "ls", "text": "a.txt"}},
		map[string]any{"toolUpdate": map[string]any{"id": "t1", "status": "completed", "rawOutput": "a.txt\n"}},
	}})
	c, _, id, _ := newSessionIn(t, f, "")
	tab := f.connectTab(c)
	f.post(c, "/api/sessions/"+id+"/prompt", map[string]string{"text": "list"})
	waitTurn(t, tab, id)

	var tool map[string]any
	for _, it := range f.transcript(c, id) {
		if it["type"] == "tool" {
			tool = it["tool"].(map[string]any)
		}
	}
	if tool == nil || tool["title"] != "ls" || tool["kind"] != "execute" || tool["status"] != "completed" ||
		tool["content"] != "a.txt" || tool["rawOutput"] != "a.txt\n" {
		t.Errorf("tool card = %v", tool)
	}
}

// The UI picks a read card's language from its file's extension.
func TestAToolCallCarriesItsLocations(t *testing.T) {
	t.Parallel()
	f := startFhWithAgent(t, script{"default": []any{
		map[string]any{"tool": map[string]any{"id": "t1", "title": "Read", "kind": "read", "status": "pending", "path": "/w/a.go"}},
		map[string]any{"toolUpdate": map[string]any{"id": "t1", "status": "completed", "path": "/w/main.go", "text": "package main"}},
	}})
	c, _, id, _ := newSessionIn(t, f, "")
	tab := f.connectTab(c)
	f.post(c, "/api/sessions/"+id+"/prompt", map[string]string{"text": "read"})
	waitTurn(t, tab, id)

	var tool map[string]any
	for _, it := range f.transcript(c, id) {
		if it["type"] == "tool" {
			tool = it["tool"].(map[string]any)
		}
	}
	// The update's locations replace the start's.
	if tool == nil || !reflect.DeepEqual(tool["paths"], []any{"/w/main.go"}) {
		t.Errorf("tool card = %v, want paths [/w/main.go]", tool)
	}
}

func TestAnEditToolCallCarriesAStructuredDiff(t *testing.T) {
	t.Parallel()
	f := startFhWithAgent(t, script{"default": []any{
		map[string]any{"tool": map[string]any{"id": "t1", "title": "Write notes.md", "kind": "edit", "status": "pending",
			"path": "notes.md", "diffNew": "one\ntwo\n"}},
		map[string]any{"toolUpdate": map[string]any{"id": "t1", "status": "completed",
			"path": "notes.md", "diffOld": "one\ntwo\n", "diffNew": "one\n"}},
	}})
	c, _, id, _ := newSessionIn(t, f, "")
	tab := f.connectTab(c)
	f.post(c, "/api/sessions/"+id+"/prompt", map[string]string{"text": "write"})
	waitTurn(t, tab, id)

	var tool map[string]any
	for _, it := range f.transcript(c, id) {
		if it["type"] == "tool" {
			tool = it["tool"].(map[string]any)
		}
	}
	if tool == nil {
		t.Fatal("no tool card")
	}
	// The update's diff replaces the start's.
	want := []diff.File{{Path: "notes.md", Removed: 1, Hunks: []diff.Hunk{{
		OldStart: 1, OldLines: 2, NewStart: 1, NewLines: 1,
		Lines: []diff.Line{{Op: " ", Text: "one"}, {Op: "-", Text: "two"}},
	}}}}
	if got := diffs(t, tool); !reflect.DeepEqual(got, want) {
		t.Errorf("diffs = %+v, want %+v", got, want)
	}
	if _, ok := tool["content"]; ok {
		t.Errorf("content = %q, want none: the diff isn't repeated as text", tool["content"])
	}
}

// Sending while Working queues the message (queued_test.go); this checks
// cancel on its own.
func TestCancelEndsTheTurn(t *testing.T) {
	t.Parallel()
	f := startFhWithAgent(t, script{"prompts": map[string]any{"long": []any{map[string]any{"waitCancel": true}}}})
	c := f.authorisedClient()
	repo := realPath(t, newRepo(t, t.TempDir(), "shop"))
	f.addProject(c, repo)
	tab := f.connectTab(c)
	id := f.startSession(c, map[string]any{"project": repo, "worktree": repo, "agent": "claude", "prompt": "long"})
	waitState(t, tab, id, "working")

	if status, _ := f.post(c, "/api/sessions/"+id+"/cancel", nil); status != http.StatusAccepted {
		t.Fatalf("cancel: status %d, want 202", status)
	}
	waitState(t, tab, id, "idle")

	items := f.transcript(c, id)
	if last := items[len(items)-1]; last["type"] != "notice" || last["text"] != "Turn cancelled." {
		t.Errorf("last item = %v, want the cancelled notice", last)
	}
}

func TestOnlyOneSessionPerWorktree(t *testing.T) {
	t.Parallel()
	f := startFhWithAgent(t, script{})
	c := f.authorisedClient()
	repo := realPath(t, newRepo(t, t.TempDir(), "shop"))
	f.addProject(c, repo)
	req := map[string]any{"project": repo, "worktree": repo, "agent": "claude"}
	f.startSession(c, req)

	if status, _ := f.post(c, "/api/sessions", req); status != http.StatusConflict {
		t.Fatalf("second Session in the same Worktree: status %d, want 409", status)
	}
}

func TestNoSessionInAnAgentWorktree(t *testing.T) {
	t.Parallel()
	f := startFhWithAgent(t, script{})
	c := f.authorisedClient()
	parent := realPath(t, t.TempDir())
	repo := newRepo(t, parent, "shop")
	agentWT := filepath.Join(parent, "agent-made")
	git(t, repo, "worktree", "add", "-q", "-b", "agent-made", agentWT)
	f.addProject(c, repo)

	status, body := f.post(c, "/api/sessions", map[string]any{"project": repo, "worktree": agentWT, "agent": "claude"})

	if status != http.StatusBadRequest || !strings.Contains(body["error"].(string), "Agent worktree") {
		t.Fatalf("status %d (%v), want 400 naming the Agent worktree", status, body)
	}
}

func TestStartRefusesAnUnknownAgent(t *testing.T) {
	t.Parallel()
	f := startFhWithAgent(t, script{})
	c := f.authorisedClient()
	repo := realPath(t, newRepo(t, t.TempDir(), "shop"))
	f.addProject(c, repo)

	status, body := f.post(c, "/api/sessions", map[string]any{"project": repo, "worktree": repo, "agent": "nope"})

	if status != http.StatusBadRequest || body["error"] != "no Agent nope" {
		t.Fatalf("status %d (%v), want 400 no Agent nope", status, body)
	}
}

func TestNewWorktreeIsCreatedNextToTheProjectAndIsNotAnAgentWorktree(t *testing.T) {
	t.Parallel()
	f := startFhWithAgent(t, script{})
	c := f.authorisedClient()
	parent := realPath(t, t.TempDir())
	origin := newRepo(t, parent, "origin")
	repo := filepath.Join(parent, "shop")
	git(t, parent, "clone", "-q", origin, repo)
	commitFile(t, repo, "local-only.txt", "not pushed\n") // the new branch must not include this
	f.addProject(c, repo)

	status, body := f.post(c, "/api/sessions", map[string]any{"project": repo, "branch": "feature/login", "agent": "claude"})
	if status != http.StatusCreated {
		t.Fatalf("status %d (%v), want 201", status, body)
	}

	want := filepath.Join(parent, "shop.worktrees", "feature", "login")
	if body["worktree"] != want || body["title"] != "feature/login" {
		t.Errorf("session = %v, want worktree %s titled feature/login", body, want)
	}
	if _, err := os.Stat(filepath.Join(want, "local-only.txt")); err == nil {
		t.Error("new Worktree started from the main tree's HEAD, want origin/main")
	}
	w := worktreeAt(t, projects(t, f.state(c))[0], want)
	if w["agent"] != false || w["branch"] != "feature/login" {
		t.Errorf("new Worktree = %v, want branch feature/login, not an Agent worktree", w)
	}
	f.stop()
	restarted := startFhWith(t, f.opts)
	w = worktreeAt(t, projects(t, restarted.state(restarted.authorisedClient()))[0], want)
	if w["agent"] != false {
		t.Errorf("after restart the Worktree fh created is an Agent worktree")
	}
}

func TestNewWorktreeRejectsABadBranchName(t *testing.T) {
	t.Parallel()
	f := startFhWithAgent(t, script{})
	c := f.authorisedClient()
	repo := realPath(t, newRepo(t, t.TempDir(), "shop"))
	f.addProject(c, repo)

	status, body := f.post(c, "/api/sessions", map[string]any{"project": repo, "branch": "bad..name", "agent": "claude"})
	if status != http.StatusBadRequest || !strings.Contains(body["error"].(string), "not a valid branch name") {
		t.Errorf("status %d (%v), want 400 with not a valid branch name", status, body)
	}
}

// A Review of a PR whose branch has no Worktree (#315, story 5) and Resume
// (#313) start a Session on a branch that already exists (#327).
func TestAWorktreeOnAnExistingLocalBranchKeepsItsCommits(t *testing.T) {
	t.Parallel()
	f := startFhWithAgent(t, script{})
	c := f.authorisedClient()
	parent := realPath(t, t.TempDir())
	repo := newRepo(t, parent, "shop")
	git(t, repo, "checkout", "-q", "-b", "fix/typo")
	commitFile(t, repo, "typo.txt", "fixed\n")
	head := git(t, repo, "rev-parse", "HEAD")
	git(t, repo, "checkout", "-q", "main")
	f.addProject(c, repo)

	status, body := f.post(c, "/api/sessions", map[string]any{"project": repo, "branch": "fix/typo", "agent": "claude"})
	if status != http.StatusCreated {
		t.Fatalf("status %d (%v), want 201", status, body)
	}

	want := filepath.Join(parent, "shop.worktrees", "fix", "typo")
	if body["worktree"] != want {
		t.Errorf("worktree = %v, want %s", body["worktree"], want)
	}
	if got := git(t, want, "rev-parse", "HEAD"); got != head {
		t.Errorf("Worktree HEAD = %s, want the branch's commit %s", got, head)
	}
	if got := git(t, want, "branch", "--show-current"); got != "fix/typo" {
		t.Errorf("Worktree on branch %q, want fix/typo", got)
	}
	if w := worktreeAt(t, projects(t, f.state(c))[0], want); w["agent"] != false {
		t.Errorf("Worktree = %v, want one fh created, not an Agent worktree", w)
	}
}

func TestAWorktreeOnABranchOnlyOnOriginTracksIt(t *testing.T) {
	t.Parallel()
	f := startFhWithAgent(t, script{})
	c := f.authorisedClient()
	parent := realPath(t, t.TempDir())
	origin := newRepo(t, parent, "origin")
	repo := filepath.Join(parent, "shop")
	git(t, parent, "clone", "-q", origin, repo)
	// A PR opened by hand from another machine: its branch is on origin only.
	git(t, origin, "checkout", "-q", "-b", "hand/opened")
	commitFile(t, origin, "hand.txt", "from elsewhere\n")
	head := git(t, origin, "rev-parse", "HEAD")
	git(t, origin, "checkout", "-q", "main")
	git(t, repo, "fetch", "-q")
	f.addProject(c, repo)

	status, body := f.post(c, "/api/sessions", map[string]any{"project": repo, "branch": "hand/opened", "agent": "claude"})
	if status != http.StatusCreated {
		t.Fatalf("status %d (%v), want 201", status, body)
	}

	want := filepath.Join(parent, "shop.worktrees", "hand", "opened")
	if got := git(t, want, "rev-parse", "HEAD"); got != head {
		t.Errorf("Worktree HEAD = %s, want origin's commit %s", got, head)
	}
	if got := git(t, want, "rev-parse", "--abbrev-ref", "hand/opened@{upstream}"); got != "origin/hand/opened" {
		t.Errorf("local branch tracks %q, want origin/hand/opened", got)
	}
}

func TestAWorktreeOnABranchCheckedOutElsewhereIsRefused(t *testing.T) {
	t.Parallel()
	f := startFhWithAgent(t, script{})
	c := f.authorisedClient()
	parent := realPath(t, t.TempDir())
	repo := newRepo(t, parent, "shop")
	other := filepath.Join(parent, "elsewhere")
	git(t, repo, "worktree", "add", "-q", "-b", "busy", other)
	f.addProject(c, repo)

	for branch, where := range map[string]string{"busy": other, "main": repo} {
		status, body := f.post(c, "/api/sessions", map[string]any{"project": repo, "branch": branch, "agent": "claude"})
		msg, _ := body["error"].(string)
		if status != http.StatusBadRequest || !strings.Contains(msg, "checked out in "+where) {
			t.Errorf("branch %s: status %d (%v), want 400 naming %s", branch, status, body, where)
		}
	}
	if _, err := os.Stat(filepath.Join(parent, "shop.worktrees")); err == nil {
		t.Error("a refused branch left a Worktree folder behind")
	}
	for _, w := range projects(t, f.state(c))[0]["worktrees"].([]any) {
		if p := w.(map[string]any)["path"]; strings.HasPrefix(p.(string), filepath.Join(parent, "shop.worktrees")) {
			t.Errorf("a refused branch left Worktree %v", p)
		}
	}
}

func TestACrashedAgentShowsItsLastStderrLines(t *testing.T) {
	t.Parallel()
	var steps []any
	for i := 1; i <= 25; i++ {
		steps = append(steps, map[string]any{"stderr": "line " + string(rune('A'+i-1))})
	}
	steps = append(steps, map[string]any{"exit": 3})
	f := startFhWithAgent(t, script{"default": steps})
	c, _, id, _ := newSessionIn(t, f, "")
	tab := f.connectTab(c)
	f.post(c, "/api/sessions/"+id+"/prompt", map[string]string{"text": "boom"})

	s := waitState(t, tab, id, "exited")

	lines, _ := s["stderr"].([]any)
	if s["reason"] != "Agent crashed" || len(lines) != 20 || lines[19] != "line Y" {
		t.Errorf("reason %v, %d stderr lines ending %v; want Agent crashed, 20, line Y", s["reason"], len(lines), lines)
	}
	info, err := os.Stat(filepath.Join(f.opts.Dir, "logs", id+".log"))
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Errorf("session log: %v, mode %v; want 0600", err, info)
	}
}

func TestStartingFhClaudeSetsDefaultModeAndItsEnvironment(t *testing.T) {
	bin := t.TempDir()
	claude := filepath.Join(bin, "claude")
	writeFile(t, claude, "#!/bin/sh\n")
	if err := os.Chmod(claude, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("ANTHROPIC_API_KEY", "sk-should-not-reach-claude")
	f := startFhWithAgent(t, script{"default": []any{
		map[string]any{"sayMode": true}, map[string]any{"say": " "},
		map[string]any{"sayEnv": "ANTHROPIC_API_KEY"}, map[string]any{"say": " "},
		map[string]any{"sayEnv": "CLAUDE_CODE_EXECUTABLE"},
	}})
	c := f.authorisedClient()
	repo := realPath(t, newRepo(t, t.TempDir(), "shop"))
	f.addProject(c, repo)
	tab := f.connectTab(c)
	id := f.startSession(c, map[string]any{"project": repo, "worktree": repo, "agent": "claude", "prompt": "env"})
	waitTurn(t, tab, id)

	items := f.transcript(c, id)
	want := "mode=default ANTHROPIC_API_KEY= CLAUDE_CODE_EXECUTABLE=" + claude
	if got := items[len(items)-1]["text"]; got != want {
		t.Errorf("agent saw %q, want %q", got, want)
	}
}

func TestTheAgentsTitleReplacesTheBranchName(t *testing.T) {
	t.Parallel()
	f := startFhWithAgent(t, script{"default": []any{map[string]any{"title": "Fix the login page"}}})
	_, tab, id, _ := newSessionIn(t, f, "title please")

	for ev := nextEvent(t, tab, waitBudget); ev != nil; ev = nextEvent(t, tab, waitBudget) {
		if s, ok := ev["session"].(map[string]any); ok && s["id"] == id && s["title"] == "Fix the login page" {
			return
		}
	}
	t.Fatal("title never changed")
}

func TestATurnEndRefreshesTheWorktrees(t *testing.T) {
	t.Parallel()
	f := startFhWithAgent(t, script{"default": []any{map[string]any{"writeFile": "made-by-agent.txt"}}})
	_, tab, _, repo := newSessionIn(t, f, "write")

	for ev := nextEvent(t, tab, waitBudget); ev != nil; ev = nextEvent(t, tab, waitBudget) {
		if ev["type"] == "projects" && worktreeAt(t, projects(t, ev)[0], repo)["uncommitted"] == float64(1) {
			return // well before the 1 h refresh interval
		}
	}
	t.Fatal("no projects event showing the Agent's new file")
}

func TestQuittingFhStopsItsAgents(t *testing.T) {
	t.Parallel()
	f := startFhWithAgent(t, script{"default": []any{map[string]any{"sayPid": true}}})
	c := f.authorisedClient()
	repo := realPath(t, newRepo(t, t.TempDir(), "shop"))
	f.addProject(c, repo)
	tab := f.connectTab(c)
	id := f.startSession(c, map[string]any{"project": repo, "worktree": repo, "agent": "claude", "prompt": "pid"})
	waitTurn(t, tab, id)
	items := f.transcript(c, id)
	pid := strings.TrimPrefix(items[len(items)-1]["text"].(string), "pid=")

	f.stop()

	if out, err := exec.Command("kill", "-0", pid).CombinedOutput(); err == nil {
		t.Errorf("Agent process %s still runs after fh quit (%s)", pid, out)
	}
}

func TestTwoPromptsAtOnceStartOnlyOneTurn(t *testing.T) {
	t.Parallel()
	f := startFhWithAgent(t, script{"default": []any{map[string]any{"waitCancel": true}}})
	c, _, id, _ := newSessionIn(t, f, "")

	statuses := make(chan int, 2)
	for range 2 {
		go func() {
			status, _ := f.post(c, "/api/sessions/"+id+"/prompt", map[string]string{"text": "go"})
			statuses <- status
		}()
	}
	got := []int{<-statuses, <-statuses}

	// Both are accepted: one starts the turn, the other becomes the Queued
	// message (#93), so only one user turn is in the transcript.
	if got[0] != http.StatusAccepted || got[1] != http.StatusAccepted {
		t.Fatalf("statuses %v, want both 202", got)
	}
	// The started turn adds its user item from its own goroutine.
	var d map[string]any
	var users []string
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) { //nolint:forbidigo // polls inside a deadline loop
		d = f.sessionDetail(c, id)
		if users = userTexts(objects(t, d, "transcript")); len(users) > 0 {
			break
		}
	}
	if !slices.Equal(users, []string{"go"}) || d["queued"] != "go" {
		t.Fatalf("user turns %v, queued %v; want one turn [go] and %q queued", users, d["queued"], "go")
	}
}

func TestAnAgentThatFailsToStartEndsExitedNotStarting(t *testing.T) {
	t.Parallel()
	// A command that runs but never speaks ACP: initialize gets no answer
	// it can use, while the process stays alive.
	dir := t.TempDir()
	writeConfig(t, dir, "[agents.claude]\ncommand = [\"cat\"]\n")
	opts := appOptions(dir)
	opts.AgentStartTimeout = 2 * time.Second // the start times out: that is what this test waits for
	f := startFhWith(t, opts)
	c := f.authorisedClient()
	repo := realPath(t, newRepo(t, t.TempDir(), "shop"))
	f.addProject(c, repo)
	tab := f.connectTab(c)

	id := f.startSession(c, map[string]any{"project": repo, "worktree": repo, "agent": "claude"})

	if s := waitState(t, tab, id, "exited"); s["reason"] != "Agent crashed" {
		t.Errorf("reason = %v, want Agent crashed", s["reason"])
	}
}

func TestAnAgentWithoutTheAskingModeSaysSoInTheConversation(t *testing.T) {
	t.Parallel()
	f := startFhWithAgent(t, script{"noDefaultMode": true})
	c, _, id, _ := newSessionIn(t, f, "")

	items := f.transcript(c, id)
	if len(items) == 0 || items[0]["type"] != "notice" || !strings.Contains(items[0]["text"].(string), "without asking") {
		t.Errorf("transcript = %v, want a notice that the Agent may act without asking", items)
	}
}

func TestANewWorktreesBranchTracksNothing(t *testing.T) {
	t.Parallel()
	f := startFhWithAgent(t, script{})
	c := f.authorisedClient()
	parent := realPath(t, t.TempDir())
	origin := newRepo(t, parent, "origin")
	repo := filepath.Join(parent, "shop")
	git(t, parent, "clone", "-q", origin, repo)
	f.addProject(c, repo)

	_, body := f.post(c, "/api/sessions", map[string]any{"project": repo, "branch": "feature", "agent": "claude"})

	wt, _ := body["worktree"].(string)
	if up := git(t, repo, "for-each-ref", "--format=%(upstream)", "refs/heads/feature"); up != "" || wt == "" {
		t.Errorf("branch feature tracks %q (worktree %q); want no upstream, so a push doesn't go to main", up, wt)
	}
}

func TestQuittingWhileAnAgentStartsLeavesNoProcessBehind(t *testing.T) {
	t.Parallel()
	pidFile := filepath.Join(t.TempDir(), "pid")
	f := startFhWithAgent(t, script{"onStart": []any{map[string]any{"pidFile": pidFile}, map[string]any{"sleepMs": 5000}}})
	c := f.authorisedClient()
	repo := realPath(t, newRepo(t, t.TempDir(), "shop"))
	f.addProject(c, repo)
	f.startSession(c, map[string]any{"project": repo, "worktree": repo, "agent": "claude"})
	var pid []byte
	for deadline := time.Now().Add(waitBudget); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) { //nolint:forbidigo // polls inside a deadline loop
		if b, err := os.ReadFile(pidFile); err == nil && len(b) > 0 {
			pid = b
			break
		}
	}
	if pid == nil {
		t.Fatal("fake agent never started")
	}

	f.stop() // the Session is still Starting

	if out, err := exec.Command("kill", "-0", string(pid)).CombinedOutput(); err == nil {
		t.Errorf("Agent process %s outlived fh (%s)", pid, out)
	}
}
