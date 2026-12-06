package app_test

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// A turn with no Ticket branch (to-tickets, retro, a Spec's revision) runs
// in a Worktree per Feature on fh/feature-<N> from origin/main, never in
// the main tree, so the doc PRs of two Features never mix (#350, ADR-0020).

// githubOriginRepo is a GitHub Project cloned from a local bare origin, so
// origin/main exists, with one commit on main that origin lacks. origin's
// URL then names GitHub, which makes the tracker GitHub; fh never fetches.
func githubOriginRepo(t *testing.T) string {
	t.Helper()
	parent := realPath(t, t.TempDir())
	seed := newRepo(t, parent, "seed")
	git(t, parent, "clone", "-q", "--bare", seed, "origin.git")
	repo := filepath.Join(parent, "shop")
	git(t, parent, "clone", "-q", filepath.Join(parent, "origin.git"), repo)
	git(t, repo, "remote", "set-url", "origin", "git@github.com:someone/shop.git")
	commitFile(t, repo, "local-only.txt", "not pushed\n") // a Feature's Worktree must not include this
	linkFakeGh(t, repo)
	return repo
}

// featureWorktree is where Feature n's Worktree goes.
func featureWorktree(repo, n string) string {
	return filepath.Join(filepath.Dir(repo), "shop.worktrees", "fh", "feature-"+n)
}

// setIssues makes the fake gh answer with issues from now on.
func setIssues(t *testing.T, issues []ghIssue) {
	t.Helper()
	b, err := json.Marshal(issuesPage(issues))
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(fakeGhDir(t), "issues.json"), string(b))
}

// waitSessionOf waits for an Autopilot Session of Feature feature other
// than those in skip.
func (f *fh) waitSessionOf(c *http.Client, feature string, skip ...string) map[string]any {
	f.t.Helper()
	for deadline := time.Now().Add(waitBudget); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) { //nolint:forbidigo // polls inside a deadline loop
	next:
		for _, s := range f.autopilotSessions(c) {
			for _, id := range skip {
				if s["id"] == id {
					continue next
				}
			}
			if link, _ := s["link"].(map[string]any); link["feature"] == feature {
				return s
			}
		}
	}
	f.t.Fatalf("Autopilot never started a Session of Feature %s; it has %v", feature, f.autopilotSessions(c))
	return nil
}

func TestTurnsWithNoTicketBranchRunInAWorktreePerFeature(t *testing.T) {
	t.Parallel()
	// Specs #10 and #20 are approved and in Now with no Tickets yet: the
	// next step of each is to-tickets.
	newFakeGh(t, []ghIssue{
		{Number: 10, Title: "Login", State: "OPEN", Labels: []string{"roadmap:now", "ready-for-agent"}},
		{Number: 20, Title: "Export", State: "OPEN", Labels: []string{"roadmap:now", "ready-for-agent"}},
	}, nil, true)
	f := startAutopilotFh(t, script{"default": []any{map[string]any{"say": "Wrote the tickets."}}}, "done")
	c := f.authorisedClient()
	repo := githubOriginRepo(t)
	f.addProject(c, repo)
	f.setAutopilot(c, repo, true)

	login := f.waitSessionOf(c, "10")
	export := f.waitSessionOf(c, "20")
	for n, s := range map[string]map[string]any{"10": login, "20": export} {
		want := featureWorktree(repo, n)
		if s["worktree"] != want {
			t.Errorf("Feature %s runs in %v, want its own Worktree %s, not the main tree", n, s["worktree"], want)
		}
		if _, err := os.Stat(filepath.Join(want, "README.md")); err != nil {
			t.Errorf("Feature %s's Worktree lacks origin/main's README.md: %v", n, err)
		}
		if _, err := os.Stat(filepath.Join(want, "local-only.txt")); err == nil {
			t.Errorf("Feature %s's Worktree started from the main tree's HEAD, want origin/main", n)
		}
		w := worktreeAt(t, projects(t, f.state(c))[0], want)
		if w["branch"] != "fh/feature-"+n || w["agent"] != false {
			t.Errorf("Feature %s's Worktree = %v, want branch fh/feature-%s, not an Agent worktree", n, w, n)
		}
	}

	// Spec #10 ships: its retro runs in the same Worktree once the
	// to-tickets Session is closed.
	loginID, _ := login["id"].(string)
	f.waitTurnEnded(c, loginID)
	if status, body := f.post(c, "/api/sessions/"+loginID+"/close", map[string]any{"confirm": true}); status != http.StatusNoContent {
		t.Fatalf("close: status %d (%v)", status, body)
	}
	setIssues(t, []ghIssue{
		{Number: 10, Title: "Login", State: "CLOSED", Labels: []string{"roadmap:now", "ready-for-agent"}, SubIssues: []int{11}},
		{Number: 11, Title: "Form", State: "CLOSED", Parent: 10},
		{Number: 20, Title: "Export", State: "OPEN", Labels: []string{"roadmap:now", "ready-for-agent"}},
	})
	boardRefresh(t, f, c, repo)
	retro := f.waitSessionOf(c, "10", loginID)
	if retro["worktree"] != featureWorktree(repo, "10") {
		t.Errorf("retro runs in %v, want Feature 10's Worktree %s", retro["worktree"], featureWorktree(repo, "10"))
	}
	if got := f.waitPrompts(c, retro["id"].(string), 1); firstLine(got[0]) != "/retro #10" {
		t.Errorf("prompt %q, want the retro of Spec #10", got[0])
	}
	f.waitTurnEnded(c, export["id"].(string))
	f.waitTurnEnded(c, retro["id"].(string))
}

func TestATicketTurnStillRunsInItsBranchsWorktree(t *testing.T) {
	t.Parallel()
	newFakeGh(t, []ghIssue{
		{Number: 30, Title: "Login", State: "OPEN", Labels: []string{"roadmap:now", "ready-for-agent"}, SubIssues: []int{31}},
		{Number: 31, Title: "Form", State: "OPEN", Labels: []string{"ready-for-agent"}, Parent: 30},
	}, nil, true)
	f := startAutopilotFh(t, script{"default": []any{map[string]any{"say": "Opened a PR."}}}, "asking")
	c := f.authorisedClient()
	repo := githubOriginRepo(t)
	f.addProject(c, repo)
	f.setAutopilot(c, repo, true)

	s := f.waitSessionOf(c, "30")
	want := filepath.Join(filepath.Dir(repo), "shop.worktrees", "31-form")
	if link, _ := s["link"].(map[string]any); link["ticket"] != "31" || s["worktree"] != want {
		t.Errorf("Session %v in %v, want Ticket 31 in its branch's Worktree %s", s["link"], s["worktree"], want)
	}
	f.waitTurnEnded(c, s["id"].(string))
}

func TestAMissingFeatureWorktreeIsRecreatedOnItsBranch(t *testing.T) {
	t.Parallel()
	newFakeGh(t, []ghIssue{
		{Number: 10, Title: "Login", State: "OPEN", Labels: []string{"roadmap:now", "ready-for-agent"}},
	}, nil, true)
	f := startAutopilotFh(t, script{"default": []any{map[string]any{"say": "Wrote the tickets."}}}, "done")
	c := f.authorisedClient()
	repo := githubOriginRepo(t)
	// An earlier turn of Feature 10 made its Worktree and committed there;
	// then the folder was deleted, but the branch stays.
	wt := featureWorktree(repo, "10")
	git(t, repo, "worktree", "add", "-q", "-b", "fh/feature-10", wt, "origin/main")
	commitFile(t, wt, "grilled.md", "decisions\n")
	if err := os.RemoveAll(wt); err != nil {
		t.Fatal(err)
	}
	f.addProject(c, repo)
	f.setAutopilot(c, repo, true)

	s := f.waitSessionOf(c, "10")
	if s["worktree"] != wt {
		t.Fatalf("Feature 10 runs in %v, want its Worktree %s again", s["worktree"], wt)
	}
	if _, err := os.Stat(filepath.Join(wt, "grilled.md")); err != nil {
		t.Errorf("the recreated Worktree lacks the branch's commit, so it started from origin/main: %v", err)
	}
	if got := git(t, wt, "branch", "--show-current"); got != "fh/feature-10" {
		t.Errorf("recreated Worktree is on %q, want fh/feature-10", got)
	}
	f.waitTurnEnded(c, s["id"].(string))
}
