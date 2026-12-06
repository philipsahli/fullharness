package app_test

import (
	"net/http"
	"os"
	"reflect"
	"strconv"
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
	// openUserGate ends the turn of userPrompt, which waits for it.
	openUserGate func()
}

// userPrompt is a message the user sends to Autopilot's Session in these
// tests. Its turn runs until openUserGate.
const userPrompt = "Rename the field."

// ownPR runs Autopilot on nowIssues until the implement turn of Ticket
// #11 has opened PR #5, which is pr (nil: behindPR) on the Session's
// branch. others are more PRs gh lists from then on. After an Update
// branch gh answers with PR #5 at a new head, its check running. No PR
// changes a screen, and every turn ends done.
func ownPR(t *testing.T, pr map[string]any, others ...map[string]any) ownedPR {
	t.Helper()
	g := newFakeGh(t, nowIssues, nil, true)
	g.setPRView(5, []string{"internal/app/app.go"}, "")
	for _, o := range others {
		g.setPRView(o["number"].(int), []string{"internal/app/app.go"}, "")
	}
	// The implement turn holds until the PR is set, as when the skill opens it.
	gate, openGate := turnGate(t)
	userGate, openUserGate := turnGate(t)
	f := startAutopilotFh(t, script{
		"default": []any{map[string]any{"waitFile": gate}, map[string]any{"say": "Opened PR #5."}},
		"prompts": map[string]any{userPrompt: []any{map[string]any{"waitFile": userGate}, map[string]any{"say": "Renamed."}}},
	}, "done")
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
	g.setPRs(append([]map[string]any{onBranch(pr)}, others...))
	openGate()
	return ownedPR{f: f, c: c, repo: repo, g: g, onBranch: onBranch, gate: gate, openGate: openGate, openUserGate: openUserGate}
}

// waitBranchUpdate waits until Feature 10's history has an update-branch
// event, and returns the history's events cut down to keys.
func (f *fh) waitBranchUpdate(c *http.Client, project string, keys ...string) []map[string]any {
	f.t.Helper()
	var events []map[string]any
	for deadline := time.Now().Add(waitBudget); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) { //nolint:forbidigo // polls inside a deadline loop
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

// ticket12 and ticket13 are Tickets a test adds to Spec #10 to see
// Autopilot take a step.
var (
	ticket12 = ghIssue{Number: 12, Title: "Errors", State: "OPEN", Labels: []string{"ready-for-agent"}, Parent: 10}
	ticket13 = ghIssue{Number: 13, Title: "Help", State: "OPEN", Labels: []string{"ready-for-agent"}, Parent: 10}
)

// spec10 is Spec #10 in Now with Ticket #11 and more.
func spec10(more ...ghIssue) []ghIssue {
	spec := ghIssue{Number: 10, Title: "Login", State: "OPEN", Labels: []string{"roadmap:now", "ready-for-agent"}, SubIssues: []int{11}}
	for _, m := range more {
		spec.SubIssues = append(spec.SubIssues, m.Number)
	}
	return append([]ghIssue{spec, nowIssues[1]}, more...)
}

// afterALook returns once Autopilot has finished a look at the Project
// that began after this call's caller saw what it waited for. It adds
// Tickets more to Spec #10 and waits for the Session Autopilot starts on
// the newest, the n-th Autopilot Session: Autopilot's looks at a Project
// run one after the other, and each ends with the pass that updates
// branches, so every look before the one that started that Session is
// over. It returns that Session's ID.
func (f *fh) afterALook(c *http.Client, project string, g ghFake, n int, more ...ghIssue) string {
	f.t.Helper()
	g.setIssues(spec10(more...))
	boardRefresh(f.t, f, c, project)
	want := more[len(more)-1].Number
	for deadline := time.Now().Add(waitBudget); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) { //nolint:forbidigo // polls inside a deadline loop
		for _, s := range f.waitAutopilotSessions(c, n) {
			if link, _ := s["link"].(map[string]any); link["ticket"] == strconv.Itoa(want) {
				return s["id"].(string)
			}
		}
	}
	f.t.Fatalf("Autopilot never started #%d", want)
	return ""
}

// noBranchUpdate checks that Autopilot updated no branch.
func (f *fh) noBranchUpdate(c *http.Client, project string, g ghFake) {
	f.t.Helper()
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

	// A merge commit, as the button adds: no --rebase.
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

	// The PR's new checks run, so another look updates nothing.
	f.waitTurnEnded(c, f.afterALook(c, repo, g, 2, ticket12))
	if got := strings.TrimSpace(g.branchUpdates()); got != "pr update-branch 5" {
		t.Errorf("gh ran %q, want %q once", got, "pr update-branch 5")
	}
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
			f.waitTurnEnded(c, f.afterALook(c, repo, g, 2, ticket12))

			f.noBranchUpdate(c, repo, g)
		})
	}
}

func TestAutopilotNeverUpdatesAPROpenedByHand(t *testing.T) {
	t.Parallel()
	// PR #5 of #11 was opened by hand and is behind: Autopilot ran
	// nothing on #11.
	g := newFakeGh(t, nowIssues, []map[string]any{behindPR()}, true)
	f := startAutopilotFh(t, script{"default": []any{map[string]any{"say": "ok"}}}, "done")
	c := f.authorisedClient()
	repo := githubRepo(t)
	f.addProject(c, repo)
	f.setAutopilot(c, repo, true)

	// Two looks: the one that starts #13 comes after the one that
	// started #12 is over.
	f.waitTurnEnded(c, f.afterALook(c, repo, g, 1, ticket12))
	f.waitTurnEnded(c, f.afterALook(c, repo, g, 2, ticket12, ticket13))

	f.noBranchUpdate(c, repo, g)
}

func TestAutopilotLeavesAPRSomeoneOpenedForItsTicketFromAnotherBranch(t *testing.T) {
	t.Parallel()
	// Autopilot's own PR #5 of #11 is up to date. PR #7 closes #11 too,
	// from a branch Autopilot never worked on, and is behind.
	theirs := ghPR(7, "hotfix", "OPEN", namedCheck("ubuntu", "COMPLETED", "SUCCESS"))
	theirs["body"] = "Closes #11"
	theirs["mergeStateStatus"] = "BEHIND"
	o := ownPR(t, mergeablePR(), theirs)
	f, c, repo, g := o.f, o.c, o.repo, o.g
	if pr := f.ticketPR(c, repo, "11"); pr["number"] != float64(7) || pr["merge"] != "behind" {
		t.Fatalf("Ticket row's newest PR %v, want #7, behind: the check below would pass for nothing", pr)
	}
	if got := f.lastStop(c, repo); got != "merge" {
		t.Fatalf("Stop point %q, want merge", got)
	}
	f.waitTurnEnded(c, f.afterALook(c, repo, g, 2, ticket12))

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
	second := f.afterALook(c, repo, g, 2, ticket12)
	f.noBranchUpdate(c, repo, g) // the PR is up to date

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
	f.waitTurnEnded(c, second)
}

func TestAutopilotWaitsWithTheUpdateWhileTheUsersTurnRunsInThePRsSession(t *testing.T) {
	t.Parallel()
	// #11 is reviewed and waits for the merge, its PR up to date.
	o := ownPR(t, mergeablePR())
	f, c, repo, g := o.f, o.c, o.repo, o.g
	if got := f.lastStop(c, repo); got != "merge" {
		t.Fatalf("Stop point %q, want merge", got)
	}
	// The user asks for one more change in the Ticket's Session, and that
	// turn runs on.
	id := f.autopilotSessions(c)[0]["id"].(string)
	if status, body := f.post(c, "/api/sessions/"+id+"/prompt", map[string]string{"text": userPrompt}); status != http.StatusAccepted {
		t.Fatalf("prompt: status %d (%v), want 202", status, body)
	}
	f.waitAutopilotState(c, id, "working")
	// main moves on: the PR is behind now. The look that starts #12 reads
	// it so, and the look that starts #13 comes after that one is over.
	g.setPRs([]map[string]any{o.onBranch(behindPR())})
	f.waitTurnEnded(c, f.afterALook(c, repo, g, 2, ticket12))
	f.waitTurnEnded(c, f.afterALook(c, repo, g, 3, ticket12, ticket13))
	f.noBranchUpdate(c, repo, g)

	// The turn ends: the Session pushes nothing more, so Autopilot updates.
	o.openUserGate()

	f.waitBranchUpdate(c, repo, "kind")
	if got := strings.TrimSpace(g.branchUpdates()); got != "pr update-branch 5" {
		t.Errorf("gh ran %q, want %q", got, "pr update-branch 5")
	}
}
