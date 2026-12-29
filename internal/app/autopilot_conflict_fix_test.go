package app_test

import (
	"net/http"
	"os"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/philipsahli/fullharness/internal/autopilot"
)

// Autopilot asks its own Session to fix conflicts, twice (#296, ADR-0016):
// for its own PR that conflicts with main, Autopilot sends the rebase turn
// by itself and records it. A turn that ends with the PR still conflicting
// is a failed try. After two, the PR waits at a Stop point and the
// Conflicts with main item shows. A PR opened by hand gets no turn.

// ownedConflict is what ownConflict set up.
type ownedConflict struct {
	f       *fh
	c       *http.Client
	repo    string
	g       ghFake
	session string // Autopilot's Session for Ticket #11
	// onBranch puts a PR on the branch of that Session.
	onBranch func(map[string]any) map[string]any
	// openRebase ends the rebase turns, which wait for it.
	openRebase func()
}

// ownConflict runs Autopilot on nowIssues until the implement turn of
// Ticket #11 has opened PR #5, which conflicts with main. Every turn ends
// done. A rebase turn runs until openRebase.
func ownConflict(t *testing.T) ownedConflict {
	t.Helper()
	return ownConflictWith(t, nil)
}

// ownConflictWith is ownConflict; a rebase turn runs rebase instead, if
// given.
func ownConflictWith(t *testing.T, rebase []any) ownedConflict {
	t.Helper()
	g := newFakeGh(t, nowIssues, nil, true)
	g.setPRView(5, []string{"internal/app/app.go"}, "")
	// The implement turn holds until the PR is set, as when the skill opens it.
	gate, openGate := turnGate(t)
	rebaseGate, openRebase := turnGate(t)
	if rebase == nil {
		rebase = []any{map[string]any{"waitFile": rebaseGate}, map[string]any{"say": "Rebased."}}
	}
	f := startAutopilotFh(t, script{
		"default": []any{map[string]any{"waitFile": gate}, map[string]any{"say": "Opened PR #5."}},
		"prompts": map[string]any{rebasePrompt: rebase},
	}, "done")
	c := f.authorisedClient()
	repo := githubRepo(t)
	f.addProject(c, repo)
	f.setAutopilot(c, repo, true)
	s := f.runningSession(c, repo)
	id := s["id"].(string)
	onBranch := func(p map[string]any) map[string]any {
		p["headRefName"] = s["title"]
		return p
	}
	g.setPRs([]map[string]any{onBranch(conflictPR())})
	openGate()
	return ownedConflict{f: f, c: c, repo: repo, g: g, session: id, onBranch: onBranch, openRebase: openRebase}
}

// rebaseTurns counts the rebase turns Session id got.
func (f *fh) rebaseTurns(c *http.Client, id string) int {
	f.t.Helper()
	n := 0
	for _, text := range userTexts(f.transcript(c, id)) {
		if text == rebasePrompt {
			n++
		}
	}
	return n
}

func TestAutopilotAsksItsSessionTwiceToFixAConflictThenStops(t *testing.T) {
	t.Parallel()
	o := ownConflict(t)
	f, c, repo, g := o.f, o.c, o.repo, o.g
	o.openRebase() // both rebase turns end at once, with the PR still conflicting

	// implement, review and its merge Stop point, two rebase turns, then
	// the Stop point.
	keys := []string{"kind", "ticket", "skill", "round", "verdict", "reason", "pr"}
	want := []map[string]any{
		{"kind": "skill", "ticket": "11", "skill": "fix-conflicts", "round": float64(1)},
		{"kind": "classified", "ticket": "11", "skill": "fix-conflicts", "round": float64(1), "verdict": "done"},
		{"kind": "skill", "ticket": "11", "skill": "fix-conflicts", "round": float64(2)},
		{"kind": "classified", "ticket": "11", "skill": "fix-conflicts", "round": float64(2), "verdict": "done"},
		{"kind": "stop", "ticket": "11", "skill": "fix-conflicts", "reason": "conflicts", "pr": float64(5)},
	}
	check := func(when string, got []map[string]any) {
		t.Helper()
		if len(got) != 10 || !reflect.DeepEqual(got[5:], want) {
			t.Fatalf("events %s\n%v\nwant them to end\n%v", when, got, want)
		}
	}
	check("after two tries", eventsOf(t, f.waitEvents(c, repo, "10", 10), "10", keys...))
	if n := f.rebaseTurns(c, o.session); n != 2 {
		t.Errorf("%d rebase turns in the PR's Session, want 2", n)
	}
	if n := len(f.autopilotSessions(c)); n != 1 {
		t.Errorf("%d Autopilot Sessions, want the Ticket's one", n)
	}
	if got := g.branchUpdates() + g.merges(); got != "" {
		t.Errorf("gh ran %q: Autopilot neither updates nor merges a conflicting PR", got)
	}

	// The Feature waits at the Stop point, and the item shows the button.
	// fh works out the statuses before the items, in the same pass: an
	// item shown before the second try can still lack tried when the
	// status already waits. So poll the item, not read it once.
	f.waitsAt(repo, "10", autopilot.ReasonConflicts)
	var it map[string]any
	for deadline := time.Now().Add(waitBudget); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) { //nolint:forbidigo // polls inside a deadline loop
		if it = f.waitConflictItems(c, 5)[5]; it["tried"] == true {
			break
		}
	}
	if it["tried"] != true || it["autopilot"] != true || it["session"] != o.session {
		t.Errorf("item %v, want Autopilot's PR after its tries, with its Session", it)
	}

	// The Stop point and the tries survive a restart: no third turn.
	f.stop()
	f = startFhWith(t, f.opts)
	c = f.authorisedClient()
	check("after a restart", eventsOf(t, f.autopilotFeatures(c, repo), "10", keys...))
	// A look with a free turn slot goes on to the conflicting PRs.
	f.unheld(repo)
	for _, feat := range f.autopilotFeatures(c, repo) {
		for _, e := range objects(t, feat, "events") {
			if e["skill"] == "fix-conflicts" && e["round"] == float64(3) {
				t.Errorf("the history has %v, want no third rebase turn", e)
			}
		}
	}
}

func TestARebaseTurnThatFixesTheConflictPutsThePRBackAtMerge(t *testing.T) {
	t.Parallel()
	o := ownConflict(t)
	f, c, repo, g := o.f, o.c, o.repo, o.g

	// The first rebase turn runs: the PR has no item, its row says so.
	f.waitFixing(c, 5)
	f.waitConflictItems(c)
	// The Agent pushes the rebase, then its turn ends.
	g.setPRs([]map[string]any{o.onBranch(mergeablePR())})
	o.openRebase()

	// Once the rebase turn's verdict is in, Autopilot is back at the merge
	// Stop point. It is recorded in the look that read the PR free of
	// conflicts and forgot its tries; a conflict set before that look
	// would count as the same conflict's second try (#654).
	f.waitVerdict(c, repo, "10", "fix-conflicts", 1)
	f.waitsAt(repo, "10", autopilot.ReasonMerge)
	fixed := eventsOf(t, f.autopilotFeatures(c, repo), "10", "kind", "skill", "round", "reason")
	stop := map[string]any{"kind": "stop", "skill": "code-review", "reason": "merge"}
	if len(fixed) != 8 || !reflect.DeepEqual(fixed[5], map[string]any{"kind": "skill", "skill": "fix-conflicts", "round": float64(1)}) ||
		!slices.ContainsFunc(fixed[6:], func(e map[string]any) bool { return reflect.DeepEqual(e, stop) }) {
		t.Fatalf("events %v, want the rebase turn, its verdict and %v", fixed, stop)
	}
	if n := f.rebaseTurns(c, o.session); n != 1 {
		t.Errorf("%d rebase turns, want 1: the first one fixed it", n)
	}
	f.waitPRItems(c, 5)
	f.waitConflictItems(c)

	// The PR conflicts again later: that conflict gets its own two tries.
	// A look past the board cache reads it at once.
	g.setPRs([]map[string]any{o.onBranch(conflictPR())})
	f.look(repo)
	for deadline := time.Now().Add(waitBudget); f.rebaseTurns(c, o.session) < 3; time.Sleep(20 * time.Millisecond) { //nolint:forbidigo // polls inside a deadline loop
		if time.Now().After(deadline) {
			t.Fatalf("%d rebase turns, want 3: two more for the new conflict", f.rebaseTurns(c, o.session))
		}
	}
}

func TestAutopilotSendsNoRebaseTurnForAPROpenedByHand(t *testing.T) {
	t.Parallel()
	// PR #5 of #11 was opened by hand and conflicts: Autopilot ran nothing
	// on #11.
	g := newFakeGh(t, nowIssues, []map[string]any{conflictPR()}, true)
	f := startAutopilotFh(t, script{"default": []any{map[string]any{"say": "ok"}}}, "done")
	c := f.authorisedClient()
	repo := githubRepo(t)
	f.addProject(c, repo)
	f.setAutopilot(c, repo, true)

	// It waits for the user's click from the start.
	if it := f.waitConflictItems(c, 5)[5]; it["tried"] != nil || it["autopilot"] != nil {
		t.Errorf("item %v, want a PR opened by hand, no tries", it)
	}
	// Autopilot works on #12, so its looks go on to the PRs of the
	// Tickets, past "nothing of Autopilot's". Then a look with a free
	// turn slot that starts nothing goes on to the conflicting PRs.
	g.setIssues(spec10(ticket12))
	f.look(repo)
	f.waitVerdict(c, repo, "10", "implement", 1)
	f.unheld(repo)

	for _, s := range f.autopilotSessions(c) {
		if n := f.rebaseTurns(c, s["id"].(string)); n != 0 {
			t.Errorf("Session %v got %d rebase turns, want none", s["title"], n)
		}
	}
	for _, feat := range f.autopilotFeatures(c, repo) {
		for _, e := range objects(t, feat, "events") {
			if e["skill"] == "fix-conflicts" {
				t.Errorf("the history has %v, want no rebase turn", e)
			}
		}
	}
	f.waitConflictItems(c, 5)
}

func TestAskTheAgentToFixAtAutopilotsStopPointIsTheUsersAnswer(t *testing.T) {
	t.Parallel()
	o := ownConflict(t)
	f, c, repo := o.f, o.c, o.repo
	o.openRebase()
	// Both tries ended: the Stop point is in the history before the click.
	f.waitVerdict(c, repo, "10", "fix-conflicts", 2)
	f.waitsAt(repo, "10", autopilot.ReasonConflicts)
	f.waitConflictItems(c, 5)

	if status, body := f.askFix(c, repo, 5); status != http.StatusAccepted || body["session"] != o.session {
		t.Fatalf("ask: status %d (%v), want 202 for Autopilot's Session", status, body)
	}
	// The click is recorded as the user's. Its turn ends with the PR still
	// conflicting, so the PR is back at the Stop point once the turn is
	// over, with no new try of Autopilot's. The turn's verdict and the Stop
	// point come in either order: the classifier answers on its own time.
	f.waitVerdict(c, repo, "10", "fix-conflicts", 3)
	f.waitsAt(repo, "10", autopilot.ReasonConflicts)
	events := eventsOf(t, f.autopilotFeatures(c, repo), "10", "kind", "answer", "reason", "verdict", "round")
	user := map[string]any{"kind": "user", "answer": "ask-fix"}
	verdict := map[string]any{"kind": "classified", "verdict": "done", "round": float64(2)}
	stop := map[string]any{"kind": "stop", "reason": "conflicts"}
	got := tail(events, 3)
	if !reflect.DeepEqual(got, []map[string]any{user, verdict, stop}) && !reflect.DeepEqual(got, []map[string]any{user, stop, verdict}) {
		t.Errorf("events end\n%v\nwant\n%v\nthen, in either order,\n%v\n%v", got, user, verdict, stop)
	}
	if n := f.rebaseTurns(c, o.session); n != 3 {
		t.Errorf("%d rebase turns, want 3: Autopilot's two and the user's", n)
	}
}

func TestAConflictWhoseRebaseSessionExitedShowsTheItemAndTheClickComesBack(t *testing.T) {
	t.Parallel()
	// Every rebase turn's Agent waits until the turn gate is open, then
	// exits before the turn ends. The test opens the turn gate, closes it
	// after Autopilot's first try, and opens it again after the click.
	gate, openGate := turnGate(t)
	o := ownConflictWith(t, []any{map[string]any{"waitFile": gate}, map[string]any{"exit": 3}})
	f, c, repo := o.f, o.c, o.repo

	// Autopilot's first try: the Session exits, the Project waits at
	// "Session exited", and Autopilot can send no second try. The item
	// shows so the user isn't left without a way forward.
	openGate()
	f.waitAutopilotState(c, o.session, "exited")
	// The first try's Agent got past the turn gate and is gone, and
	// Autopilot sends no second try before the click, so closing the turn
	// gate holds only the clicked Session's turn and the ones after it.
	if err := os.Remove(gate); err != nil {
		t.Fatal(err)
	}
	f.waitsAt(repo, "10", autopilot.ReasonExited)
	it := f.waitConflictItems(c, 5)[5]
	if it["starts"] != "Claude Code" {
		t.Errorf("item %v, want Ask the Agent to fix to start a new Session", it)
	}

	// The click starts a new Session in the PR's Worktree. Its turn holds on
	// the turn gate until the test has read it: once its Agent exits, Autopilot
	// sends its own try in another Session and closes this one (#715).
	status, body := f.askFix(c, repo, 5)
	if status != http.StatusAccepted || body["started"] != true {
		t.Fatalf("ask: status %d (%v), want 202 with a Session started", status, body)
	}
	if got := f.waitFirstTurn(c, body["session"].(string)); got != rebasePrompt {
		t.Errorf("the new Session's first turn is %q, want the rebase", got)
	}
	// Its Agent exits too, the PR still conflicts, and the item is back for
	// the next click.
	openGate()
	f.waitConflictItems(c, 5)
}
