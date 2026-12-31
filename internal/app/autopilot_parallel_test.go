package app_test

import (
	"net/http"
	"slices"
	"testing"
	"time"

	"github.com/philipsahli/fullharness/internal/autopilot"
)

// Up to N Autopilot turns per Project, one per Feature (#352, ADR 0020),
// end to end with the fake gh, the fake Agent and a git fixture. Autopilot
// looks once an hour here, so each start comes from the switch or from the
// end of a turn, never from the tick.

// threeSpecsInNow is Spec #10 with Startable Tickets #11 and #12, Spec #20
// with #21 and Spec #30 with #31, all in Now.
var threeSpecsInNow = append(slices.Clone(twoSpecsInNow),
	ghIssue{Number: 30, Title: "Audit", State: "OPEN", Labels: []string{"roadmap:now", "ready-for-agent"}, SubIssues: []int{31}},
	ghIssue{Number: 31, Title: "Log", State: "OPEN", Labels: []string{"ready-for-agent"}, Parent: 30})

// gatedTurns is an fh on issues whose Agent does steps in each turn; every
// turn end is verdict.
func gatedTurns(t *testing.T, issues []ghIssue, verdict string, steps ...any) (f *fh, c *http.Client, repo string) {
	t.Helper()
	opts := autopilotOptions(t, t.TempDir(), script{"default": steps}, verdicts(t, verdict))
	opts.AutopilotInterval = time.Hour
	f = startFhWith(t, opts)
	c = f.authorisedClient()
	repo = githubOriginRepo(t)
	fakeGh(t, issues, nil, true)
	f.addProject(c, repo)
	return f, c, repo
}

var untilGate = []any{map[string]any{"waitFile": worktreeGate}, map[string]any{"say": "Opened a PR."}}

// startedTickets are the Tickets of Autopilot's Sessions, sorted.
func (f *fh) startedTickets(c *http.Client) []string {
	f.t.Helper()
	var out []string
	for _, s := range f.autopilotSessions(c) {
		link, _ := s["link"].(map[string]any)
		n, _ := link["ticket"].(string)
		out = append(out, n)
	}
	slices.Sort(out)
	return out
}

// wantTickets checks what Autopilot has started once a look at repo does
// nothing more.
func (f *fh) wantTickets(c *http.Client, repo string, want ...string) autopilot.Look {
	f.t.Helper()
	l := f.settle(repo)
	if got := f.startedTickets(c); !slices.Equal(got, want) {
		f.t.Fatalf("Autopilot started Tickets %v, want %v", got, want)
	}
	return l
}

func TestTwoFeaturesRunAtOnceAndTheThirdStartsWhenOneEnds(t *testing.T) {
	t.Parallel()
	f, c, repo := gatedTurns(t, threeSpecsInNow, "done", untilGate...)
	tab := f.connectTab(c)
	// The setting is untouched: it reads 2.
	f.setAutopilot(c, repo, true)

	// One look, the switch's, starts the two lowest issue numbers.
	f.waitAutopilotSessions(c, 2)
	l := f.look(repo)
	if len(l.Did) != 0 {
		t.Errorf("a second look did %+v, want nothing: the first filled both turns", l.Did)
	}
	// #12 is Startable too, but Login has a turn.
	f.wantTickets(c, repo, "11", "21")
	login, search := f.waitSessionOf(c, "10"), f.waitSessionOf(c, "20")
	if login["worktree"] == search["worktree"] || login["worktree"] == repo || search["worktree"] == repo {
		t.Errorf("Worktrees %v and %v, want one for each Feature and not the main tree", login["worktree"], search["worktree"])
	}
	if st := lookStatus(t, l, "30"); st.Kind != autopilot.StatusIdle || st.Reason != autopilot.ReasonProjectBusy {
		t.Errorf("Audit %+v, want idle, Project busy", st)
	}
	// The event and a new tab's snapshot name both, ascending (#353).
	both := []any{"10", "20"}
	if got := busyWith(waitIdleReason(t, tab, "30", "project-busy")); !slices.Equal(got, both) {
		t.Errorf("the event says Audit is busy with %v, want %v", got, both)
	}
	if got := busyWith(snapshotStatus(t, f, c, "30")); !slices.Equal(got, both) {
		t.Errorf("the snapshot says Audit is busy with %v, want %v", got, both)
	}

	// Search has nothing left once its turn ends, so its turn goes to Audit.
	openWorktreeGate(t, search)
	audit := f.waitSessionOf(c, "30")
	f.wantTickets(c, repo, "11", "21", "31")
	openWorktreeGate(t, login)
	next := f.waitSessionOf(c, "10", login["id"].(string))
	f.wantTickets(c, repo, "11", "12", "21", "31")
	openWorktreeGate(t, audit)
	openWorktreeGate(t, next)
}

func TestLoweringTheTurnsAtOnceStopsNothingAndStartsNothing(t *testing.T) {
	t.Parallel()
	f, c, repo := gatedTurns(t, threeSpecsInNow, "asking", untilGate...)
	f.setAutopilotTurns(c, repo, 2)
	f.waitAutopilotSessions(c, 2)
	login, search := f.waitSessionOf(c, "10"), f.waitSessionOf(c, "20")

	f.setAutopilotTurns(c, repo, 1)
	if l := f.wantTickets(c, repo, "11", "21"); len(l.Turns) != 2 {
		t.Errorf("turns %+v after lowering to 1, want both running on", l.Turns)
	}
	// One turn ends, one still runs: that is the setting.
	openWorktreeGate(t, login)
	f.waitVerdict(c, repo, "10", "implement", 1)
	f.wantTickets(c, repo, "11", "21")
	openWorktreeGate(t, search)
	openWorktreeGate(t, f.waitSessionOf(c, "30"))
}

func TestRaisingTheTurnsAtOnceStartsTheNextFeatureAtOnce(t *testing.T) {
	t.Parallel()
	f, c, repo := gatedTurns(t, threeSpecsInNow, "done", untilGate...)
	f.setAutopilotTurns(c, repo, 1)
	f.waitAutopilotSessions(c, 1)
	f.wantTickets(c, repo, "11") // 1: the lowest issue number alone, as before #352

	f.setAutopilotTurns(c, repo, 3)
	f.waitAutopilotSessions(c, 3)
	f.wantTickets(c, repo, "11", "21", "31")
	for _, s := range f.autopilotSessions(c) {
		openWorktreeGate(t, s)
	}
}

// Moving a Feature out of Now stops no turn, and that turn still counts.
func TestATurnOfAFeatureThatLeftNowCountsUntilItEnds(t *testing.T) {
	t.Parallel()
	f, c, repo := gatedTurns(t, threeSpecsInNow, "done", untilGate...)
	f.setAutopilotTurns(c, repo, 2)
	f.waitAutopilotSessions(c, 2)
	login := f.waitSessionOf(c, "10")

	moved := slices.Clone(threeSpecsInNow)
	moved[0].Labels = []string{"roadmap:next", "ready-for-agent"}
	setIssues(t, moved)
	if st := lookStatus(t, f.wantTickets(c, repo, "11", "21"), "10"); !st.OutsideNow {
		t.Fatalf("Login %+v, want its turn running outside Now, or this proves nothing", st)
	}

	openWorktreeGate(t, login)
	openWorktreeGate(t, f.waitSessionOf(c, "30"))
	openWorktreeGate(t, f.waitSessionOf(c, "20"))
}

// Login's turn asks for a permission and keeps its turn; once allowed, it
// ends at a question, which takes none, and Audit starts.
func TestAPermissionWaitTakesATurnAndAQuestionTakesNone(t *testing.T) {
	t.Parallel()
	f, c, repo := gatedTurns(t, threeSpecsInNow, "asking",
		map[string]any{"permission": map[string]any{"id": "p1", "title": "Edit form.go", "kind": "edit"}},
		map[string]any{"say": "Which login method?"})
	f.setAutopilotTurns(c, repo, 2)
	f.waitAutopilotSessions(c, 2)
	login, search := f.waitSessionOf(c, "10"), f.waitSessionOf(c, "20")
	request := map[any]string{}
	for _, s := range []map[string]any{login, search} {
		f.waitAutopilotState(c, s["id"].(string), "waiting")
	}
	for _, r := range objects(t, f.state(c), "inbox") {
		request[r["session"]], _ = r["id"].(string)
	}
	f.wantTickets(c, repo, "11", "21")

	if status, body := f.answer(c, request[login["id"]], "allow"); status != http.StatusNoContent {
		t.Fatalf("answer: status %d (%v)", status, body)
	}
	f.waitSessionOf(c, "30")
	l := f.wantTickets(c, repo, "11", "21", "31")
	if st := lookStatus(t, l, "10"); st.Kind != autopilot.StatusWaiting || st.Reason != autopilot.ReasonAsking {
		t.Errorf("Login %+v, want waiting at its question", st)
	}
	if len(l.Turns) != 2 {
		t.Errorf("turns %+v, want Search's and Audit's", l.Turns)
	}
}

func TestTheUsersOwnSessionsTakeNoTurn(t *testing.T) {
	t.Parallel()
	f, c, repo := gatedTurns(t, threeSpecsInNow, "done", untilGate...)
	// Two Sessions the user started run for as long as the test does.
	var mine []map[string]any
	for _, branch := range []string{"mine-1", "mine-2"} {
		status, s := f.post(c, "/api/sessions", map[string]any{"project": repo, "agent": "claude", "branch": branch, "prompt": "go"})
		if status != http.StatusCreated {
			t.Fatalf("start %s: status %d (%v)", branch, status, s)
		}
		mine = append(mine, s)
	}
	f.setAutopilotTurns(c, repo, 2)
	f.waitAutopilotSessions(c, 2)
	f.wantTickets(c, repo, "11", "21")
	running := 0
	for _, s := range objects(t, f.state(c), "sessions") {
		if s["autopilot"] != true && s["state"] == "working" {
			running++
		}
	}
	if running != 2 {
		t.Errorf("%d of the user's Sessions run, want 2, or this proves nothing", running)
	}
	for _, s := range append(mine, f.autopilotSessions(c)...) {
		openWorktreeGate(t, s)
	}
}
