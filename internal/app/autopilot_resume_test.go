package app_test

import (
	"net/http"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
)

// Autopilot resumes a Branch with no Session (#563, ADR-0017): a Ticket
// whose branch has commits that are not merged, with no live Session in
// its Worktree and no open PR. For a Feature in Now it starts /implement
// #N with "continue from the commits already on this branch" in that
// branch's Worktree, creating one on the branch if there is none, before
// any Startable Ticket. It does so once per head commit, and never in an
// Agent worktree.

// continueNote is the part of the resume's prompt the tests look for.
const continueNote = "continue from the commits already on this branch"

// resumeIssues: Spec #10 in Now with Ticket #11, whose branch 11-form the
// tests give commits, and Ticket #12, Startable.
var resumeIssues = []ghIssue{
	{Number: 10, Title: "Login", State: "OPEN", Labels: []string{"roadmap:now", "ready-for-agent"}, SubIssues: []int{11, 12}},
	{Number: 11, Title: "Form", State: "OPEN", Labels: []string{"ready-for-agent"}, Parent: 10},
	{Number: 12, Title: "Errors", State: "OPEN", Labels: []string{"ready-for-agent"}, Parent: 10},
}

// leftoverBranch puts two commits on a new branch from start in repo's
// main tree, then checks main out again: a branch with no Worktree.
func leftoverBranch(t *testing.T, repo, branch, start string) string {
	t.Helper()
	git(t, repo, "checkout", "-q", "-b", branch, start)
	twoCommits(t, repo)
	head := git(t, repo, "rev-parse", "HEAD")
	git(t, repo, "checkout", "-q", "main")
	return head
}

// skipReview tells the Agent not to run the review Autopilot runs next.
const skipReview = "Skip the skill's code-review step: fh runs the review next."

// turnEndNote is how every turn that builds something is told to end.
const turnEndNote = "Run the checks in the foreground, and end your turn only when every command you started has finished. " +
	"End with a short report of what you did, not with a question. Ask only when you can't finish without the answer."

// checkBuildNote checks that an implement prompt says how to get to a PR
// and how to end the turn (#752), and that it skips the skill's own review
// only when Autopilot reviews the result.
func checkBuildNote(t *testing.T, prompt string, reviewed bool) {
	t.Helper()
	for _, line := range []string{
		"Run this repo's full checks (`make check`, if it has that) before you open the PR.",
		"Open the PR without asking once they pass, then wait for its CI (`scripts/wait-ci.sh <PR number>`, if the repo has it).",
		"Put open questions and the decisions you made in the PR description, not in your last message.",
		"Don't merge the PR and don't ask for the merge: fh offers it to the user.",
		turnEndNote,
	} {
		if !strings.Contains(prompt, line) {
			t.Errorf("prompt %q, want it to say %q", prompt, line)
		}
	}
	if got := strings.Contains(prompt, skipReview); got != reviewed {
		t.Errorf("prompt %q: skips the skill's review = %v, want %v", prompt, got, reviewed)
	}
}

// checkNoPRNote checks the implement prompt of a Project with no GitHub
// remote: no PR can open there and fh reviews nothing, so the prompt asks
// for no PR and keeps the skill's own review.
func checkNoPRNote(t *testing.T, prompt string) {
	t.Helper()
	if !strings.Contains(prompt, "Run this repo's full checks (`make check`, if it has that). "+turnEndNote) {
		t.Errorf("prompt %q, want the checks and how to end the turn", prompt)
	}
	for _, line := range []string{"Open the PR without asking", skipReview} {
		if strings.Contains(prompt, line) {
			t.Errorf("prompt %q, want no %q without a GitHub remote", prompt, line)
		}
	}
}

// promptOf is the first prompt of Session s, once its turn ended.
func (f *fh) promptOf(c *http.Client, s map[string]any) string {
	f.t.Helper()
	id, _ := s["id"].(string)
	f.waitTurnEnded(c, id)
	got := userTexts(f.transcript(c, id))
	if len(got) == 0 {
		f.t.Fatalf("Session %s has no prompt", id)
	}
	return got[0]
}

// waitIdleReasons reads events from tab until an "autopilot" event gives
// Feature id an idle status with exactly these idle reasons, in order.
func waitIdleReasons(t *testing.T, tab *websocket.Conn, id string, reasons ...string) {
	t.Helper()
	deadline := time.Now().Add(waitBudget)
	for time.Now().Before(deadline) {
		ev := nextEvent(t, tab, time.Until(deadline))
		if ev == nil {
			break
		}
		s := statusIn(t, ev, "statuses", id)
		if ev["type"] != "autopilot" || s == nil || s["kind"] != "idle" {
			continue
		}
		var got []string
		list, _ := s["reasons"].([]any)
		for _, w := range list {
			r, _ := w.(map[string]any)["reason"].(string)
			got = append(got, r)
		}
		if slices.Equal(got, reasons) {
			return
		}
	}
	t.Fatalf("Feature %s never became idle with reasons %v", id, reasons)
}

func (f *fh) closeSession(c *http.Client, id string) {
	f.t.Helper()
	if status, body := f.post(c, "/api/sessions/"+id+"/close", map[string]any{"confirm": true}); status != http.StatusNoContent {
		f.t.Fatalf("close session %s: status %d (%v)", id, status, body)
	}
}

func checkResumes(t *testing.T, s map[string]any, prompt, ticket, worktree string) {
	t.Helper()
	if link, _ := s["link"].(map[string]any); link["ticket"] != ticket {
		t.Errorf("Autopilot started %v first, want the resume of Ticket %s", link, ticket)
	}
	if wt, _ := s["worktree"].(string); wt != worktree {
		t.Errorf("worktree %q, want the branch's Worktree %q", wt, worktree)
	}
	// The Ticket's ref follows: #N on GitHub, its file on the local tracker.
	if !strings.HasPrefix(firstLine(prompt), "/implement ") {
		t.Errorf("prompt %q, want the implement skill", prompt)
	}
	if !strings.Contains(prompt, continueNote) {
		t.Errorf("prompt %q, want it to say %q", prompt, continueNote)
	}
	if strings.Contains(firstLine(prompt), "#") {
		checkBuildNote(t, prompt, true)
	} else {
		checkNoPRNote(t, prompt) // the local-tracker tests have no remote
	}
}

func TestAutopilotResumesABranchWithNoSessionInItsWorktreeBeforeAStartableTicket(t *testing.T) {
	t.Parallel()
	f := startAutopilotFh(t, script{"default": []any{map[string]any{"say": "ok"}}}, "asking")
	c := f.authorisedClient()
	repo := githubOriginRepo(t)
	fakeGh(t, resumeIssues, nil, true)
	f.addProject(c, repo)
	// fh's own Worktree on the branch, whose Session the user closed.
	wt := fhWorktree(t, f, c, repo, "11-form")
	twoCommits(t, wt)

	f.setAutopilot(c, repo, true)
	s := f.waitAutopilotSessions(c, 1)[0]
	prompt := f.promptOf(c, s)
	checkResumes(t, s, prompt, "11", wt)
	if firstLine(prompt) != "/implement #11" {
		t.Errorf("prompt %q, want /implement #11", firstLine(prompt))
	}
}

func TestAResumeWithNoWorktreeCreatesOneOnTheBranch(t *testing.T) {
	t.Parallel()
	f := startAutopilotFh(t, script{"default": []any{map[string]any{"say": "ok"}}}, "asking")
	c := f.authorisedClient()
	repo := githubOriginRepo(t)
	head := leftoverBranch(t, repo, "11-form", "origin/main")
	fakeGh(t, resumeIssues, nil, true)
	f.addProject(c, repo)

	f.setAutopilot(c, repo, true)
	s := f.waitAutopilotSessions(c, 1)[0]
	wt := filepath.Join(filepath.Dir(repo), "shop.worktrees", "11-form")
	checkResumes(t, s, f.promptOf(c, s), "11", wt)
	if got := git(t, wt, "rev-parse", "HEAD"); got != head {
		t.Errorf("the new Worktree is at %s, want the branch's head %s", got, head)
	}
}

// The resume is an Autopilot turn: it waits while another Feature's turn
// takes the Project's one turn, and starts once that turn ended done.
func TestAResumeWaitsWhileAnotherFeatureTakesTheTurn(t *testing.T) {
	t.Parallel()
	f := startAutopilotFh(t, script{"default": []any{map[string]any{"waitFile": worktreeGate}, map[string]any{"say": "ok"}}}, "done")
	c := f.authorisedClient()
	repo := realPath(t, newRepo(t, t.TempDir(), "shop"))
	scratch(t, repo, "login/spec.md", nowSpec("Login"))
	scratch(t, repo, "login/issues/01-form.md", ticket("01", "Login form", "ready-for-agent", "None"))
	scratch(t, repo, "search/spec.md", nowSpec("Search"))
	scratch(t, repo, "search/issues/01-box.md", ticket("01", "Search box", "ready-for-agent", "None"))
	leftoverBranch(t, repo, "01-box", "main")
	f.addProject(c, repo)
	tab := f.connectTab(c)
	f.setAutopilotTurns(c, repo, 1)

	login := f.waitAutopilotSessions(c, 1)[0]
	if link, _ := login["link"].(map[string]any); link["feature"] != "login" {
		t.Fatalf("Autopilot started %v first, want login", link)
	}
	// Search has a branch with no Session, and the Project is busy: both
	// reasons, in that order, and no resume while Login's turn runs.
	waitIdleReasons(t, tab, "search", "no-session", "project-busy")
	time.Sleep(300 * time.Millisecond) //nolint:forbidigo // #533: Autopilot looks every 50 ms
	if n := len(f.autopilotSessions(c)); n != 1 {
		t.Fatalf("%d Autopilot Sessions while Login's turn runs, want 1", n)
	}

	openWorktreeGate(t, login)
	id, _ := login["id"].(string)
	s := f.waitSessionOf(c, "search", id)
	openWorktreeGate(t, s)
	checkResumes(t, s, f.promptOf(c, s), "01", filepath.Join(filepath.Dir(repo), "shop.worktrees", "01-box"))
}

// Once per head commit: a resume that ended with the branch's head where
// it was isn't repeated. Autopilot records a Stop point, and the Feature
// says the Ticket has a branch but no Session. A new commit on the branch
// lets a resume start again.
func TestAutopilotResumesOncePerHeadCommit(t *testing.T) {
	t.Parallel()
	f := startAutopilotFh(t, script{"default": []any{map[string]any{"say": "ok"}}}, "done")
	c := f.authorisedClient()
	repo := realPath(t, newRepo(t, t.TempDir(), "shop"))
	scratch(t, repo, "login/spec.md", nowSpec("Login"))
	scratch(t, repo, "login/issues/01-form.md", ticket("01", "Login form", "ready-for-agent", "None"))
	head := leftoverBranch(t, repo, "01-form", "main")
	f.addProject(c, repo)
	tab := f.connectTab(c)
	f.setAutopilot(c, repo, true)

	first := f.waitAutopilotSessions(c, 1)[0]
	wt := filepath.Join(filepath.Dir(repo), "shop.worktrees", "01-form")
	checkResumes(t, first, f.promptOf(c, first), "01", wt)
	// Once the turn end is classified, the user closes the Session: the
	// branch has no Session again, at the same head.
	f.waitEvents(c, repo, "login", 2)
	id, _ := first["id"].(string)
	f.closeSession(c, id)

	why, _ := waitIdleReason(t, tab, "login", "no-session")["why"].(map[string]any)
	if why["ticket"] != "01" {
		t.Errorf("idle reason %v, want Ticket 01", why)
	}
	events := eventsOf(t, f.waitEvents(c, repo, "login", 3), "login", "kind", "ticket", "skill", "reason", "resume")
	if len(events) != 3 || events[0]["kind"] != "skill" || events[0]["resume"] != head ||
		events[2]["kind"] != "stop" || events[2]["reason"] != "no-session" {
		t.Errorf("history %v, want the resume at %s, its turn end, then the no-session Stop point", events, head)
	}
	f.noAutopilotSessionFor(c, 300*time.Millisecond)

	commitFile(t, wt, "more.txt", "3\n")
	second := f.waitAutopilotSessions(c, 1)[0]
	checkResumes(t, second, f.promptOf(c, second), "01", wt)
}

// startsOnlyTicket12 checks that Autopilot's first Session is the plain
// start of Startable Ticket #12, and that its history names no other
// Ticket, not even a resume that failed to start. A resume of #11 would
// have come first, so this fails if Autopilot tried one.
func (f *fh) startsOnlyTicket12(c *http.Client, repo string) {
	f.t.Helper()
	s := f.waitAutopilotSessions(c, 1)[0]
	if link, _ := s["link"].(map[string]any); link["ticket"] != "12" {
		f.t.Fatalf("Autopilot started %v, want the Startable Ticket #12", link)
	}
	if prompt := f.promptOf(c, s); strings.Contains(prompt, continueNote) {
		f.t.Errorf("prompt %q, want a plain start", prompt)
	}
	for _, e := range eventsOf(f.t, f.autopilotFeatures(c, repo), "10", "kind", "ticket") {
		if e["ticket"] != "12" {
			f.t.Errorf("history has %v, want only Ticket #12's turn", e)
		}
	}
}

// An open PR leaves the Ticket at Review: its branch is not a Branch with
// no Session, though it is ahead and no Session runs on it.
func TestABranchWithAnOpenPRIsNotResumed(t *testing.T) {
	t.Parallel()
	f := startAutopilotFh(t, script{"default": []any{map[string]any{"say": "ok"}}}, "asking")
	c := f.authorisedClient()
	repo := githubOriginRepo(t)
	leftoverBranch(t, repo, "11-form", "origin/main")
	fakeGh(t, resumeIssues, []map[string]any{ghPR(5, "11-form", "OPEN")}, true)
	f.addProject(c, repo)

	f.setAutopilot(c, repo, true)
	f.startsOnlyTicket12(c, repo)
}

// A branch checked out in an Agent worktree is never resumed: fh never
// starts a Session there. The Feature says why instead.
func TestABranchInAnAgentWorktreeIsNotResumedAndSaysWhy(t *testing.T) {
	t.Parallel()
	f := startAutopilotFh(t, script{"default": []any{map[string]any{"say": "ok"}}}, "done")
	c := f.authorisedClient()
	repo := githubOriginRepo(t)
	agentWt := filepath.Join(realPath(t, t.TempDir()), "agent-11")
	git(t, repo, "worktree", "add", "-q", "-b", "11-form", agentWt, "origin/main")
	twoCommits(t, agentWt)
	fakeGh(t, resumeIssues, nil, true)
	f.addProject(c, repo)
	tab := f.connectTab(c)

	f.setAutopilot(c, repo, true)
	f.startsOnlyTicket12(c, repo)
	// #12's turn ended done and nothing is left to start: the Feature is
	// idle, and says why #11 waits.
	why, _ := waitIdleReason(t, tab, "10", "agent-worktree")["why"].(map[string]any)
	if why["ticket"] != "11" {
		t.Errorf("idle reason %v, want Ticket 11", why)
	}
}
