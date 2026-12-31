package app_test

import (
	"net/http"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/philipsahli/fullharness/internal/autopilot"
)

// The Inbox item "#N has a branch but no Session" with Resume (#564,
// ADR-0017): a Branch with no Session gets it when Autopilot won't resume
// the branch itself, because the Feature is outside Now, the Project has
// Autopilot off, the branch is in an Agent worktree, Autopilot's resume at
// this head made no progress, or the Feature waits for the user at a Stop
// point. Resume starts /implement #N with the
// continue note in the branch's Worktree, through the start Autopilot's
// resume uses.

// outsideNow are resumeIssues with Spec #10 outside Now.
var outsideNow = []ghIssue{
	{Number: 10, Title: "Login", State: "OPEN", Labels: []string{"ready-for-agent"}, SubIssues: []int{11, 12}},
	resumeIssues[1], resumeIssues[2],
}

// waitNoSessionItems waits until the snapshot's "#N has a branch but no
// Session" items are those of the Tickets want, in any order, and returns
// them by Ticket.
func (f *fh) waitNoSessionItems(c *http.Client, want ...string) map[string]map[string]any {
	f.t.Helper()
	return waitItems(f, c, "noSession", func(it map[string]any) string {
		n, _ := it["ticket"].(string)
		return n
	}, want)
}

// resume posts Resume for feature's Ticket ticket.
func (f *fh) resume(c *http.Client, repo, feature, ticket string) (int, map[string]any) {
	f.t.Helper()
	return f.post(c, "/api/branches/resume", map[string]any{"project": repo, "feature": feature, "ticket": ticket})
}

func TestABranchWithNoSessionThatAutopilotWontResumeGetsAnInboxItem(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		issues    []ghIssue
		autopilot bool
	}{
		"the Feature is outside Now":    {outsideNow, true},
		"the Project has Autopilot off": {resumeIssues, false},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := startAutopilotFh(t, script{"default": []any{map[string]any{"say": "ok"}}}, "done")
			c := f.authorisedClient()
			repo := githubOriginRepo(t)
			leftoverBranch(t, repo, "11-form", "origin/main")
			fakeGh(t, tc.issues, nil, true)
			f.addProject(c, repo)
			if tc.autopilot {
				f.setAutopilot(c, repo, true)
			}

			item := f.waitNoSessionItems(c, "11")["11"]

			want := map[string]any{"kind": "noSession", "project": repo, "feature": "10", "featureTitle": "Login",
				"ticket": "11", "ticketTitle": "Form", "branch": "11-form", "starts": "Claude Code"}
			for k, v := range want {
				if item[k] != v {
					t.Errorf("item %s = %v, want %v", k, item[k], v)
				}
			}
			// No Worktree on the branch yet: Resume makes one.
			if item["worktree"] != nil || item["agentWorktree"] != nil {
				t.Errorf("item %v, want no Worktree and no Agent worktree", item)
			}
			f.noAutopilotSessionFor(c, 300*time.Millisecond)
		})
	}
}

// A branch in an Agent worktree gets the item, but no Resume: fh never
// starts a Session there.
func TestABranchInAnAgentWorktreeGetsAnItemButNoResume(t *testing.T) {
	t.Parallel()
	f := startAutopilotFh(t, script{"default": []any{map[string]any{"say": "ok"}}}, "done")
	c := f.authorisedClient()
	repo := githubOriginRepo(t)
	agentWt := filepath.Join(realPath(t, t.TempDir()), "agent-11")
	git(t, repo, "worktree", "add", "-q", "-b", "11-form", agentWt, "origin/main")
	twoCommits(t, agentWt)
	fakeGh(t, outsideNow, nil, true)
	f.addProject(c, repo)

	item := f.waitNoSessionItems(c, "11")["11"]
	if item["agentWorktree"] != true || item["worktree"] != agentWt {
		t.Errorf("item %v, want the Agent worktree %s", item, agentWt)
	}

	if status, body := f.resume(c, repo, "10", "11"); status != http.StatusConflict {
		t.Fatalf("resume: status %d (%v), want 409", status, body)
	}
	if n := len(objects(t, f.state(c), "sessions")); n != 0 {
		t.Errorf("%d Sessions after a refused Resume, want none", n)
	}
}

// For a Feature in Now with Autopilot on, Autopilot resumes the branch
// itself: no item while it can still do so, here while another Feature's
// turn takes the Project's slot. Once its resume ended with the head where it
// was, Autopilot stops, and the item shows. Audit, outside Now, always has
// its item, so the test knows fh has worked the items out.
func TestAFeatureInNowGetsTheItemOnlyAfterItsResumeMadeNoProgress(t *testing.T) {
	t.Parallel()
	f := startAutopilotFh(t, script{"default": []any{map[string]any{"waitFile": worktreeGate}, map[string]any{"say": "ok"}}}, "done")
	c := f.authorisedClient()
	repo := realPath(t, newRepo(t, t.TempDir(), "shop"))
	scratch(t, repo, "login/spec.md", nowSpec("Login"))
	scratch(t, repo, "login/issues/01-form.md", ticket("01", "Login form", "ready-for-agent", "None"))
	scratch(t, repo, "search/spec.md", nowSpec("Search"))
	scratch(t, repo, "search/issues/01-box.md", ticket("01", "Search box", "ready-for-agent", "None"))
	scratch(t, repo, "audit/spec.md", "# Audit log\n\n**Status:** ready-for-agent\n")
	scratch(t, repo, "audit/issues/01-log.md", ticket("01", "Write log", "ready-for-agent", "None"))
	leftoverBranch(t, repo, "01-box", "main")
	leftoverBranch(t, repo, "01-log", "main")
	f.addProject(c, repo)
	tab := f.connectTab(c)
	f.setAutopilotTurns(c, repo, 1)

	login := f.waitAutopilotSessions(c, 1)[0]
	waitIdleReasons(t, tab, "search", "no-session", "project-busy")
	byFeature := func(it map[string]any) string { s, _ := it["feature"].(string); return s }
	waitItems(f, c, "noSession", byFeature, []string{"audit"})

	openWorktreeGate(t, login)
	id, _ := login["id"].(string)
	s := f.waitSessionOf(c, "search", id)
	waitItems(f, c, "noSession", byFeature, []string{"audit"})
	openWorktreeGate(t, s)
	f.waitTurnEnded(c, s["id"].(string))
	f.waitEvents(c, repo, "search", 2)
	f.closeSession(c, s["id"].(string))

	item := waitItems(f, c, "noSession", byFeature, []string{"audit", "search"})["search"]
	if item["ticket"] != "01" || item["branch"] != "01-box" {
		t.Errorf("item %v, want Ticket 01 on 01-box", item)
	}
}

func TestResumeStartsTheTurnInTheBranchsWorktreeAndRefusesASecond(t *testing.T) {
	t.Parallel()
	f := startAutopilotFh(t, script{"default": []any{map[string]any{"say": "ok"}}}, "done")
	c := f.authorisedClient()
	repo := githubOriginRepo(t)
	fakeGh(t, outsideNow, nil, true)
	f.addProject(c, repo)
	wt := fhWorktree(t, f, c, repo, "11-form")
	twoCommits(t, wt)
	if item := f.waitNoSessionItems(c, "11")["11"]; item["worktree"] != wt {
		t.Errorf("item %v, want the Worktree %s", item, wt)
	}

	status, body := f.resume(c, repo, "10", "11")
	if status != http.StatusAccepted {
		t.Fatalf("resume: status %d (%v)", status, body)
	}
	id, _ := body["session"].(string)
	s, ok := f.sessionByID(c, id)
	if !ok {
		t.Fatalf("no Session %s after Resume", id)
	}
	if s["worktree"] != wt {
		t.Errorf("worktree %v, want the branch's Worktree %s", s["worktree"], wt)
	}
	if link, _ := s["link"].(map[string]any); link["feature"] != "10" || link["ticket"] != "11" {
		t.Errorf("link %v, want Ticket #11 of #10", link)
	}
	// The user's click, not Autopilot's turn.
	if s["autopilot"] == true {
		t.Errorf("Session %v, want the user's", s)
	}
	prompt := f.waitFirstTurn(c, id)
	if firstLine(prompt) != "/implement #11" || !strings.Contains(prompt, continueNote) {
		t.Errorf("prompt %q, want /implement #11 with %q", prompt, continueNote)
	}
	checkBuildNote(t, prompt, false) // the user's Session: Autopilot doesn't review it

	// The Session lives on: a second Resume would start a second Session
	// on the same branch.
	if status, body := f.resume(c, repo, "10", "11"); status != http.StatusConflict {
		t.Fatalf("second resume: status %d (%v), want 409", status, body)
	}
	if n := len(objects(t, f.state(c), "sessions")); n != 1 {
		t.Errorf("%d Sessions, want the one Resume started", n)
	}
}

// The item goes once a live Session runs in the branch's Worktree, once a
// PR is open on the branch, and once the branch is merged.
func TestTheNoSessionItemGoesOnceTheBranchIsWorkedOnOrDone(t *testing.T) {
	t.Parallel()
	for name, gone := range map[string]func(t *testing.T, f *fh, c *http.Client, repo, head string, setPRs func([]map[string]any)){
		"a live Session": func(t *testing.T, f *fh, c *http.Client, repo, _ string, _ func([]map[string]any)) {
			if status, body := f.resume(c, repo, "10", "11"); status != http.StatusAccepted {
				t.Fatalf("resume: status %d (%v)", status, body)
			}
		},
		"an open PR": func(t *testing.T, f *fh, c *http.Client, repo, _ string, setPRs func([]map[string]any)) {
			setPRs([]map[string]any{ghPR(5, "11-form", "OPEN")})
			if _, err := f.tryBoard(c, repo, true); err != nil {
				t.Fatal(err)
			}
		},
		"merged into origin/main": func(t *testing.T, f *fh, c *http.Client, repo, head string, _ func([]map[string]any)) {
			git(t, repo, "update-ref", "refs/remotes/origin/main", head)
			if status, body := f.post(c, "/api/projects/refresh", nil); status != http.StatusNoContent {
				t.Fatalf("refresh: status %d (%v)", status, body)
			}
			if _, err := f.tryBoard(c, repo, true); err != nil {
				t.Fatal(err)
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := startAutopilotFh(t, script{"default": []any{map[string]any{"say": "ok"}}}, "done")
			c := f.authorisedClient()
			repo := githubOriginRepo(t)
			head := leftoverBranch(t, repo, "11-form", "origin/main")
			_, _, setPRs := fakeGhLogged(t, outsideNow, nil, true)
			f.addProject(c, repo)
			f.waitNoSessionItems(c, "11")

			gone(t, f, c, repo, head, setPRs)

			f.waitNoSessionItems(c)
		})
	}
}

// localNowRepo is a local markdown Project with Specs login and search in
// Now, each with Ticket 01. login's is Startable; search's branch 01-box
// has commits and no Session.
func localNowRepo(t *testing.T) string {
	t.Helper()
	repo := realPath(t, newRepo(t, t.TempDir(), "shop"))
	scratch(t, repo, "login/spec.md", nowSpec("Login"))
	scratch(t, repo, "login/issues/01-form.md", ticket("01", "Login form", "ready-for-agent", "None"))
	scratch(t, repo, "search/spec.md", nowSpec("Search"))
	scratch(t, repo, "search/issues/01-box.md", ticket("01", "Search box", "ready-for-agent", "None"))
	leftoverBranch(t, repo, "01-box", "main")
	return repo
}

// A local markdown board reads its PRs from gh. When gh fails, the board
// still reads, without PRs, and a branch with an open PR looks like a
// Branch with no Session. Resume then refuses: it can't tell (#664 review).
func TestResumeRefusesWhenGhCantSayWhetherAPRUsesTheBranch(t *testing.T) {
	t.Parallel()
	f := startAutopilotFh(t, script{"default": []any{map[string]any{"say": "ok"}}}, "done")
	c := f.authorisedClient()
	repo := githubOriginRepo(t)
	scratch(t, repo, "login/spec.md", "# Login\n")
	scratch(t, repo, "login/issues/01-form.md", ticket("01", "Login form", "ready-for-agent", "None"))
	leftoverBranch(t, repo, "01-form", "origin/main")
	// The PR on 01-form is open, but gh is logged out, so fh can't see it.
	fakeGh(t, nil, []map[string]any{ghPR(5, "01-form", "OPEN")}, false)
	f.addProject(c, repo)

	if status, body := f.resume(c, repo, "login", "01"); status != http.StatusBadGateway {
		t.Fatalf("resume: status %d (%v), want 502", status, body)
	}
	if n := len(objects(t, f.state(c), "sessions")); n != 0 {
		t.Errorf("%d Sessions after a refused Resume, want none", n)
	}
}

// Autopilot resumes a Branch with no Session of a Feature in Now itself,
// once the turn that takes the Project's slot ends. A Resume click meanwhile (the
// item was there a moment ago, before the Feature went to Now) is refused,
// so the user and Autopilot don't both start on the branch (#664 review).
func TestResumeRefusesABranchAutopilotResumesItself(t *testing.T) {
	t.Parallel()
	f := startAutopilotFh(t, script{"default": []any{map[string]any{"waitFile": worktreeGate}, map[string]any{"say": "ok"}}}, "done")
	c := f.authorisedClient()
	repo := localNowRepo(t)
	f.addProject(c, repo)
	tab := f.connectTab(c)
	f.setAutopilotTurns(c, repo, 1)
	login := f.waitAutopilotSessions(c, 1)[0]
	waitIdleReasons(t, tab, "search", "no-session", "project-busy")

	status, body := f.resume(c, repo, "search", "01")
	if status != http.StatusConflict || body["reason"] != "autopilot-resumes" {
		t.Fatalf("resume: status %d (%v), want 409 autopilot-resumes", status, body)
	}
	if n := len(objects(t, f.state(c), "sessions")); n != 1 {
		t.Errorf("%d Sessions, want only login's", n)
	}

	// Autopilot then resumes it, as it said.
	openWorktreeGate(t, login)
	id, _ := login["id"].(string)
	if s := f.waitSessionOf(c, "search", id); s["autopilot"] != true {
		t.Errorf("search's Session %v, want Autopilot's", s)
	}
}

// Another Feature's Stop point (here login's turn ended asking the user)
// doesn't keep Autopilot from search's branch: it resumes the branch
// itself (#351). A branch of the held Feature gets the item
// (TestEveryHeldFeaturesBranchWithNoSessionGetsItsItem).
func TestAutopilotResumesABranchWhileAnotherFeatureWaitsAtAStopPoint(t *testing.T) {
	t.Parallel()
	f := startAutopilotFh(t, script{"default": []any{map[string]any{"say": "Which colour?"}}}, "asking")
	c := f.authorisedClient()
	repo := localNowRepo(t)
	f.addProject(c, repo)
	f.setAutopilotTurns(c, repo, 1)
	login := f.waitAutopilotSessions(c, 1)[0]

	s := f.waitSessionOf(c, "search", login["id"].(string))
	checkResumes(t, s, f.promptOf(c, s), "01", filepath.Join(filepath.Dir(repo), "shop.worktrees", "01-box"))
	if st := f.waitsAt(repo, "login", autopilot.ReasonAsking); st.Session != login["id"] {
		t.Errorf("login %+v, want still waiting in Session %v", st, login["id"])
	}
}

// Autopilot's resume Session exited before its turn ended: Autopilot
// waits for the user, and the item shows. The user's Resume starts the
// user's Session, and leaves Autopilot's Exited Session open, since closing
// it is how the user hands the Feature back to Autopilot (#664 review).
func TestResumeAfterAutopilotsResumeExitedStartsTheUsersSession(t *testing.T) {
	t.Parallel()
	exit := 0
	f := startAutopilotFh(t, script{"default": []any{map[string]any{"exit": exit}}}, "done")
	c := f.authorisedClient()
	repo := realPath(t, newRepo(t, t.TempDir(), "shop"))
	scratch(t, repo, "search/spec.md", nowSpec("Search"))
	scratch(t, repo, "search/issues/01-box.md", ticket("01", "Search box", "ready-for-agent", "None"))
	leftoverBranch(t, repo, "01-box", "main")
	f.addProject(c, repo)
	f.setAutopilot(c, repo, true)
	auto := f.waitAutopilotSessions(c, 1)[0]
	autoID, _ := auto["id"].(string)
	f.waitAutopilotState(c, autoID, "exited")
	byFeature := func(it map[string]any) string { s, _ := it["feature"].(string); return s }
	waitItems(f, c, "noSession", byFeature, []string{"search"})

	status, body := f.resume(c, repo, "search", "01")
	if status != http.StatusAccepted {
		t.Fatalf("resume: status %d (%v)", status, body)
	}
	id, _ := body["session"].(string)
	s, ok := f.sessionByID(c, id)
	if !ok {
		t.Fatalf("no Session %s after Resume", id)
	}
	if s["autopilot"] == true {
		t.Errorf("Session %v, want the user's", s)
	}
	if s["worktree"] != auto["worktree"] {
		t.Errorf("worktree %v, want the branch's Worktree %v", s["worktree"], auto["worktree"])
	}
	if _, ok := f.sessionByID(c, autoID); !ok {
		t.Errorf("Autopilot's Exited Session %s was closed, want it left open", autoID)
	}
}

// Git checks a branch out twice with --force. Resume then finds the Agent
// worktree on the branch and refuses with 409, as Ask the Agent to fix
// does, not a 500 (#664 review). `git worktree list` sorts by path, so the
// Agent worktree, next to shop.worktrees, is listed before fh's: the item
// names fh's Worktree, and only startOnBranch sees the Agent worktree.
func TestResumeRefusesABranchAlsoCheckedOutInAnAgentWorktree(t *testing.T) {
	t.Parallel()
	f := startAutopilotFh(t, script{"default": []any{map[string]any{"say": "ok"}}}, "done")
	c := f.authorisedClient()
	repo := githubOriginRepo(t)
	fakeGh(t, outsideNow, nil, true)
	f.addProject(c, repo)
	wt := fhWorktree(t, f, c, repo, "11-form")
	twoCommits(t, wt)
	agentWt := filepath.Join(filepath.Dir(repo), "agent-11")
	git(t, repo, "worktree", "add", "-q", "-f", agentWt, "11-form")
	if status, body := f.post(c, "/api/projects/refresh", nil); status != http.StatusNoContent {
		t.Fatalf("refresh: status %d (%v)", status, body)
	}
	f.waitNoSessionItems(c, "11")

	status, body := f.resume(c, repo, "10", "11")
	if status != http.StatusConflict || body["reason"] != "agent-worktree" {
		t.Fatalf("resume: status %d (%v), want 409 agent-worktree", status, body)
	}
	if n := len(objects(t, f.state(c), "sessions")); n != 0 {
		t.Errorf("%d Sessions after a refused Resume, want none", n)
	}
}
