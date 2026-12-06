package app_test

import (
	"net/http"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"
)

// Autopilot updates the branch of its own behind PRs (#294, ADR-0016): a
// PR from a Session Autopilot started that is only behind main gets
// `gh pr update-branch` without a click, and the Autopilot history says
// so. Autopilot never updates a PR opened by hand, and never merges.

// nowIssues are Spec #10, in Now, with Ticket #11.
var nowIssues = []ghIssue{
	{Number: 10, Title: "Login", State: "OPEN", Labels: []string{"roadmap:now", "ready-for-agent"}, SubIssues: []int{11}},
	{Number: 11, Title: "Form", State: "OPEN", Labels: []string{"ready-for-agent"}, Parent: 10},
}

// ownedPR is what ownPR set up.
type ownedPR struct {
	f    *fh
	c    *http.Client
	repo string
	g    ghFake
	// onBranch puts a PR on the branch of Autopilot's Session for #11.
	onBranch func(map[string]any) map[string]any
	// gate is the file every turn of the fake Agent waits for; openGate
	// writes it. ownPR has opened it.
	gate     string
	openGate func()
}

// ownPR runs Autopilot on nowIssues until the implement turn of Ticket
// #11 has opened PR #5, which is pr (nil: behindPR) on the Session's
// branch. After an Update branch gh answers with that PR at a new head,
// its check running. The PR changes no screen, and every turn ends done.
func ownPR(t *testing.T, pr map[string]any) ownedPR {
	t.Helper()
	g := newFakeGh(t, nowIssues, nil, true)
	g.setPRView(5, []string{"internal/app/app.go"}, "")
	// The implement turn holds until the PR is set, as when the skill opens it.
	gate, openGate := turnGate(t)
	f := startAutopilotFh(t, script{"default": []any{map[string]any{"waitFile": gate}, map[string]any{"say": "Opened PR #5."}}}, "done")
	c := f.authorisedClient()
	repo := githubRepo(t)
	f.addProject(c, repo)
	f.setAutopilot(c, repo, true)
	s := f.waitAutopilotSessions(c, 1)[0]
	onBranch := func(p map[string]any) map[string]any {
		p["headRefName"] = s["title"]
		return p
	}
	if pr == nil {
		pr = behindPR()
	}
	g.afterBranchUpdate([]map[string]any{onBranch(updatedPR(""))})
	g.setPRs([]map[string]any{onBranch(pr)})
	openGate()
	return ownedPR{f: f, c: c, repo: repo, g: g, onBranch: onBranch, gate: gate, openGate: openGate}
}

// waitBranchUpdate waits until Feature 10's history has an update-branch
// event, and returns the history's events cut down to keys.
func (f *fh) waitBranchUpdate(c *http.Client, project string, keys ...string) []map[string]any {
	f.t.Helper()
	var events []map[string]any
	for deadline := time.Now().Add(waitBudget); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		events = eventsOf(f.t, f.waitEvents(c, project, "10", 1), "10", keys...)
		for _, e := range events {
			if e["kind"] == "update-branch" {
				return events
			}
		}
	}
	f.t.Fatalf("Autopilot never recorded an Update branch: %v", events)
	return nil
}

// noBranchUpdate checks, after Autopilot looked at the Project a few
// times more, that it updated no branch. The caller has waited for the
// event that makes the PR Autopilot's to look at; the sleep can only let
// a wrong update through, never fail a right fh.
func (f *fh) noBranchUpdate(c *http.Client, project string, g ghFake) {
	f.t.Helper()
	time.Sleep(300 * time.Millisecond) // Autopilot looks every 50 ms
	if got := g.branchUpdates(); got != "" {
		f.t.Errorf("gh ran %q, want no update", got)
	}
	for _, feat := range f.autopilotFeatures(c, project) {
		for _, e := range objects(f.t, feat, "events") {
			if e["kind"] == "update-branch" {
				f.t.Errorf("the history has %v, want no Update branch", e)
			}
		}
	}
}

func TestAutopilotUpdatesTheBranchOfItsOwnBehindPR(t *testing.T) {
	t.Parallel()
	o := ownPR(t, nil)
	f, c, repo, g := o.f, o.c, o.repo, o.g

	// Not before the review ended: Autopilot leaves the branch alone while
	// a turn of the Ticket runs. Then the update and the merge Stop point
	// come in either order: they don't wait for each other.
	keys := []string{"kind", "ticket", "verdict", "reason", "pr"}
	turns := []map[string]any{
		{"kind": "skill", "ticket": "11"},
		{"kind": "classified", "ticket": "11", "verdict": "done"},
		{"kind": "skill", "ticket": "11"},
		{"kind": "classified", "ticket": "11", "verdict": "done"},
	}
	stop := map[string]any{"kind": "stop", "ticket": "11", "reason": "merge"}
	update := map[string]any{"kind": "update-branch", "ticket": "11", "pr": float64(5)}
	check := func(when string, got []map[string]any) {
		t.Helper()
		ok := len(got) == 6 && reflect.DeepEqual(got[:4], turns) &&
			(reflect.DeepEqual(got[4:], []map[string]any{stop, update}) || reflect.DeepEqual(got[4:], []map[string]any{update, stop}))
		if !ok {
			t.Fatalf("events %s\n%v\nwant\n%v\nthen, in either order,\n%v\n%v", when, got, turns, stop, update)
		}
	}
	check("after the review", eventsOf(t, f.waitEvents(c, repo, "10", 6), "10", keys...))

	// A merge commit, as the button adds: no --rebase. The PR's new checks
	// run, so more looks update nothing and add no event.
	time.Sleep(300 * time.Millisecond)
	if got := strings.TrimSpace(g.branchUpdates()); got != "pr update-branch 5" {
		t.Errorf("gh ran %q, want %q once", got, "pr update-branch 5")
	}
	if got := g.merges(); got != "" {
		t.Errorf("gh merged %q: Autopilot never merges", got)
	}
	// The update is no Stop point and ends none: the Ticket still waits
	// for the user's merge.
	if st := statusIn(t, f.state(c), "autopilot", "10"); st["kind"] != "waiting" || st["reason"] != "merge" {
		t.Errorf("Autopilot status %v, want waiting at merge", st)
	}

	f.stop()
	f = startFhWith(t, f.opts)
	c = f.authorisedClient()
	check("after a restart", eventsOf(t, f.autopilotFeatures(c, repo), "10", keys...))
}

func TestAutopilotUpdatesNoPRThatIsNotOnlyBehind(t *testing.T) {
	t.Parallel()
	with := func(change func(map[string]any)) map[string]any {
		pr := behindPR()
		change(pr)
		return pr
	}
	for name, pr := range map[string]map[string]any{
		"running check": with(func(p map[string]any) {
			p["statusCheckRollup"] = []map[string]any{namedCheck("ubuntu", "IN_PROGRESS", "")}
		}),
		"failed check": with(func(p map[string]any) {
			p["statusCheckRollup"] = []map[string]any{namedCheck("ubuntu", "COMPLETED", "FAILURE")}
		}),
		"conflicts with main": with(func(p map[string]any) { p["mergeStateStatus"] = "DIRTY" }),
		"up to date":          mergeablePR(),
		"Draft":               with(func(p map[string]any) { p["isDraft"] = true }),
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			o := ownPR(t, pr)
			f, c, repo, g := o.f, o.c, o.repo, o.g
			// The review ended and the Ticket waits for the merge: were the
			// PR only behind, Autopilot would update it now.
			if got := f.lastStop(c, repo); got != "merge" {
				t.Fatalf("Stop point %q, want merge", got)
			}

			f.noBranchUpdate(c, repo, g)
		})
	}
}

func TestAutopilotNeverUpdatesAPROpenedByHand(t *testing.T) {
	t.Parallel()
	// PR #5 of #11 was opened by hand and is behind. #12 is Startable:
	// its Session shows that Autopilot looked at the Feature.
	byHand := behindPR()
	g := newFakeGh(t, []ghIssue{
		{Number: 10, Title: "Login", State: "OPEN", Labels: []string{"roadmap:now", "ready-for-agent"}, SubIssues: []int{11, 12}},
		{Number: 11, Title: "Form", State: "OPEN", Labels: []string{"ready-for-agent"}, Parent: 10},
		{Number: 12, Title: "Errors", State: "OPEN", Labels: []string{"ready-for-agent"}, Parent: 10},
	}, []map[string]any{byHand}, true)
	f := startAutopilotFh(t, script{"default": []any{map[string]any{"say": "ok"}}}, "asking")
	c := f.authorisedClient()
	repo := githubRepo(t)
	f.addProject(c, repo)
	f.setAutopilot(c, repo, true)

	s := f.waitAutopilotSessions(c, 1)[0]
	if link, _ := s["link"].(map[string]any); link["ticket"] != "12" {
		t.Fatalf("Autopilot started %v, want #12", s)
	}
	f.waitTurnEnded(c, s["id"].(string))

	f.noBranchUpdate(c, repo, g)
}

func TestAutopilotUpdatesItsPRWhileAnotherTicketHoldsTheProject(t *testing.T) {
	t.Parallel()
	// #11 is reviewed and waits for the merge, its PR up to date.
	o := ownPR(t, mergeablePR())
	f, c, repo, g := o.f, o.c, o.repo, o.g
	if got := f.lastStop(c, repo); got != "merge" {
		t.Fatalf("Stop point %q, want merge", got)
	}
	// Then #12 shows up, and its implement turn runs on: it waits for the
	// gate, and a running turn holds the Project.
	if err := os.Remove(o.gate); err != nil {
		t.Fatal(err)
	}
	g.setIssues([]ghIssue{
		{Number: 10, Title: "Login", State: "OPEN", Labels: []string{"roadmap:now", "ready-for-agent"}, SubIssues: []int{11, 12}},
		nowIssues[1],
		{Number: 12, Title: "Errors", State: "OPEN", Labels: []string{"ready-for-agent"}, Parent: 10},
	})
	boardRefresh(t, f, c, repo)
	second := f.waitAutopilotSessions(c, 2)
	if got := g.branchUpdates(); got != "" {
		t.Fatalf("gh ran %q for a PR that is up to date", got)
	}

	// main moves on: the PR is behind now.
	g.setPRs([]map[string]any{o.onBranch(behindPR())})
	boardRefresh(t, f, c, repo)

	keys := []string{"kind", "ticket", "pr"}
	events := f.waitBranchUpdate(c, repo, keys...)
	if want := map[string]any{"kind": "update-branch", "ticket": "11", "pr": float64(5)}; !reflect.DeepEqual(events[len(events)-1], want) {
		t.Errorf("events %v, want them to end with %v", events, want)
	}
	if got := strings.TrimSpace(g.branchUpdates()); got != "pr update-branch 5" {
		t.Errorf("gh ran %q, want %q", got, "pr update-branch 5")
	}

	// Let #12's turn end, so its Session no longer writes to fh's folder
	// when the test removes it.
	o.openGate()
	for _, s := range second {
		if link, _ := s["link"].(map[string]any); link["ticket"] == "12" {
			f.waitTurnEnded(c, s["id"].(string))
		}
	}
}
