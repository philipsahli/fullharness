package app_test

import (
	"bytes"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/philipsahli/fullharness/internal/app"
	"github.com/philipsahli/fullharness/internal/autopilot"
)

// The cap on Autopilot turns across Projects, and "Machine busy" (#354,
// ADR 0020), end to end with the fake gh, the fake Agent and git fixtures.
// Autopilot looks once an hour here, so a start comes from a switch or from
// a turn that is free, never from the tick.

// oneTicketEach is Spec #10 with Startable Ticket #11 and Spec #20 with
// #21, both in Now.
var oneTicketEach = []ghIssue{
	{Number: 10, Title: "Login", State: "OPEN", Labels: []string{"roadmap:now", "ready-for-agent"}, SubIssues: []int{11}},
	{Number: 11, Title: "Form", State: "OPEN", Labels: []string{"ready-for-agent"}, Parent: 10},
	{Number: 20, Title: "Search", State: "OPEN", Labels: []string{"roadmap:now", "ready-for-agent"}, SubIssues: []int{21}},
	{Number: 21, Title: "Box", State: "OPEN", Labels: []string{"ready-for-agent"}, Parent: 20},
}

// waitSessionIn waits for the Autopilot Session of Feature feature in the
// Project at repo.
func (f *fh) waitSessionIn(c *http.Client, repo, feature string) map[string]any {
	f.t.Helper()
	for deadline := time.Now().Add(waitBudget); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) { //nolint:forbidigo // polls inside a deadline loop
		for _, s := range f.autopilotSessions(c) {
			if link, _ := s["link"].(map[string]any); s["project"] == repo && link["feature"] == feature {
				return s
			}
		}
	}
	f.t.Fatalf("Autopilot never started a Session of Feature %s in %s; it has %v", feature, repo, f.autopilotSessions(c))
	return nil
}

// config.toml has no [autopilot] table, so the cap is 3. Two Projects have
// 2 turns at once each: three start, and the fourth starts in the other
// Project as soon as one of the three is over, however it ends.
func TestAFourthTurnWaitsForTheCapAcrossProjects(t *testing.T) {
	t.Parallel()
	exits := []any{map[string]any{"waitFile": worktreeGate}, map[string]any{"exit": 3}}
	for _, c := range []struct {
		name    string
		verdict string
		steps   []any
		closes  bool // the user closes the Session while its turn runs
	}{
		{name: "the turn ends done", verdict: "done", steps: untilGate},
		{name: "the turn ends at a question", verdict: "asking", steps: untilGate},
		{name: "the Session exits", verdict: "done", steps: exits},
		{name: "the user closes the Session", verdict: "done", steps: untilGate, closes: true},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			f, cl, shop := gatedTurns(t, oneTicketEach, c.verdict, c.steps...)
			notes := githubOriginRepo(t)
			f.addProject(cl, notes)
			f.setAutopilotTurns(cl, shop, 2)
			f.waitAutopilotSessions(cl, 2)
			f.setAutopilotTurns(cl, notes, 2)
			f.waitAutopilotSessions(cl, 3)

			l := f.settle(notes)
			if st := lookStatus(t, l, "20"); st.Kind != autopilot.StatusIdle || !slices.Equal(reasonsOf(st), []autopilot.Reason{autopilot.ReasonMachineBusy}) {
				t.Errorf("Search in the second Project %+v, want idle, only Machine busy", st)
			}
			f.settle(shop)
			if n := len(f.autopilotSessions(cl)); n != 3 {
				t.Fatalf("%d Autopilot turns started, want 3", n)
			}

			login := f.waitSessionIn(cl, shop, "10")
			if c.closes {
				if status, body := f.post(cl, "/api/sessions/"+login["id"].(string)+"/close", map[string]any{"confirm": true}); status != http.StatusNoContent {
					t.Fatalf("close: status %d (%v)", status, body)
				}
			} else {
				openWorktreeGate(t, login)
			}
			fourth := f.waitSessionIn(cl, notes, "20")
			for _, s := range []map[string]any{fourth, f.waitSessionIn(cl, shop, "20"), f.waitSessionIn(cl, notes, "10")} {
				openWorktreeGate(t, s)
			}
		})
	}
}

func reasonsOf(st autopilot.Status) []autopilot.Reason {
	var out []autopilot.Reason
	for _, w := range st.Reasons {
		out = append(out, w.Reason)
	}
	return out
}

// max_turns = 1: the second Project's Feature says "Machine busy" in the
// event, in fh.log and in fh status as soon as the first Project's turn
// runs, though nothing changed in its own Project, and it stops saying so
// when that turn ends.
func TestMachineBusyShowsWhereverTheStatusShows(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	logs := newLogSink()
	opts := autopilotOptions(t, dir, script{"default": untilGate}, verdicts(t, "done"))
	opts.AutopilotInterval = time.Hour
	opts.Stderr = logs
	cfg, err := os.ReadFile(filepath.Join(dir, "config.toml"))
	if err != nil {
		t.Fatal(err)
	}
	writeConfig(t, dir, string(cfg)+"\n[autopilot]\nmax_turns = 1\n")
	f := startFhWith(t, opts)
	c := f.authorisedClient()
	project := func(name, feature, label string) string {
		repo := realPath(t, newRepo(t, t.TempDir(), name))
		scratch(t, repo, feature+"/spec.md", nowSpec(feature))
		scratch(t, repo, feature+"/issues/01-form.md", ticket("01", "Form", label, "None"))
		f.addProject(c, repo)
		return repo
	}
	shop := project("shop", "login", "ready-for-agent")
	notes := project("notes", "audit", "needs-info") // nothing to start
	tab := f.connectTab(c)
	f.setAutopilot(c, notes, true)
	waitIdleReason(t, tab, "audit", "nothing-to-start")

	f.setAutopilot(c, shop, true)
	login := f.waitSessionIn(c, shop, "login")
	waitIdleReason(t, tab, "audit", "machine-busy")
	line := nextStatus(t, logs, "audit", "idle")
	for field(line, "reason") != "machine-busy" {
		line = nextStatus(t, logs, "audit", "idle")
	}
	var out bytes.Buffer
	if err := app.PrintStatus(f.opts.Dir, &out, false); err != nil {
		t.Fatal(err)
	}
	if want := "#audit audit: Idle · Machine busy\n"; !strings.Contains(out.String(), want) {
		t.Errorf("fh status printed\n%s\nwant a line with %q", out.String(), want)
	}

	openWorktreeGate(t, login)
	waitIdleReason(t, tab, "audit", "nothing-to-start")
}
