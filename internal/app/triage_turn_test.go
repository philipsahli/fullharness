package app_test

import (
	"bytes"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/philipsahli/fullharness/internal/app"
	"github.com/philipsahli/fullharness/internal/autopilot"
)

// The triage turn (#703): with nothing to build, Autopilot runs /triage on
// the oldest Untriaged issue in the main tree, in propose-only mode. The
// turn end is the Project's Triage proposal Stop point, which takes no turn
// slot, and nothing is written to GitHub.

// triageOf is the Triage proposal Stop point in l's decision; ok is false
// when the Project waits at none.
func triageOf(l autopilot.Look) (st autopilot.Status, ok bool) {
	for _, s := range l.Statuses {
		if autopilot.ProjectOwn(s.Feature) && s.Reason == autopilot.ReasonTriageProposal {
			return s, true
		}
	}
	return autopilot.Status{}, false
}

func TestAutopilotTriagesTheOldestUntriagedIssueAndWritesNothing(t *testing.T) {
	t.Parallel()
	// Untriaged issues, one even labelled Now: nothing in Now to build.
	g := newFakeGh(t, []ghIssue{
		{Number: 1, Title: "A plain bug", State: "OPEN", Labels: []string{"roadmap:now", "needs-triage"}},
		{Number: 2, Title: "Idea: dark mode", State: "OPEN"},
	}, nil, true)
	said := "A bug with a clear fix.\n\n```fh-triage\nlabels: bug, ready-for-agent\nparent: none\ncomment:\nA plain bug: ready to build.\n```"
	f := startSlowAutopilotFh(t, script{"default": []any{map[string]any{"say": said}}}, "done")
	c := f.authorisedClient()
	repo := githubRepo(t)
	f.addProject(c, repo)
	f.setAutopilot(c, repo, true)

	s := f.waitAutopilotSessions(c, 1)[0]
	id, _ := s["id"].(string)
	if s["worktree"] != repo {
		t.Errorf("worktree %v, want the main tree, as the board's Triage button", s["worktree"])
	}
	f.waitTurnEnded(c, id)
	prompts := userTexts(f.transcript(c, id))
	if len(prompts) != 1 || !strings.HasPrefix(prompts[0], "/triage #1\n") {
		t.Fatalf("prompts %q, want one /triage on #1, the oldest issue", prompts)
	}
	for _, want := range []string{"Write nothing to GitHub", "no gh issue edit, no gh issue comment", "```fh-triage\nlabels:"} {
		if !strings.Contains(prompts[0], want) {
			t.Errorf("the triage prompt\n%s\nwant it to say %q", prompts[0], want)
		}
	}

	f.waitVerdict(c, repo, "", autopilot.SkillTriage, 1)
	l := f.settle(repo)
	st, ok := triageOf(l)
	want := autopilot.TriageProposal{Labels: []string{"bug", "ready-for-agent"}, Comment: "A plain bug: ready to build."}
	if !ok || st.Kind != autopilot.StatusWaiting || st.Ticket != "1" || st.Triage == nil || !reflect.DeepEqual(*st.Triage, want) {
		t.Fatalf("Triage proposal %+v %+v (found %v), want waiting on #1 with %+v; statuses %+v", st, st.Triage, ok, want, l.Statuses)
	}
	if len(l.Turns) > 0 {
		t.Errorf("turns %+v, want none: a Triage proposal takes no turn slot", l.Turns)
	}
	if n := len(f.autopilotSessions(c)); n != 1 {
		t.Errorf("%d Autopilot Sessions, want 1: no second triage turn while the proposal waits", n)
	}
	if w := g.edits() + g.issueComments() + g.unexpected(); w != "" {
		t.Errorf("gh was asked to write:\n%s\nwant nothing before the user accepts", w)
	}

	// fh status reads the status goroutine's last round: poll until that
	// round has the Stop point.
	const line = "  Waiting · Triage proposal · #1\n"
	var text string
	for deadline := time.Now().Add(waitBudget); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) { //nolint:forbidigo // polls inside a deadline loop
		var out bytes.Buffer
		if err := app.PrintStatus(f.opts.Dir, &out, false); err != nil {
			t.Fatal(err)
		}
		if text = out.String(); strings.Contains(text, line) {
			break
		}
	}
	if !strings.Contains(text, line) {
		t.Errorf("fh status printed\n%s\nwant a line %q", text, line)
	}
}

// fh.log has one "autopilot status" line for each of the Project's Stop
// points, also while it waits at Roadmap candidates and a Triage proposal
// at once: both have no Feature, and neither logs again while it stays.
func TestATriageProposalAndRoadmapCandidatesLogOneLineEach(t *testing.T) {
	t.Parallel()
	// #1 is Untriaged; Next is empty, so the triage turn's proposal waits
	// alone first.
	g := newFakeGh(t, []ghIssue{{Number: 1, Title: "A plain bug", State: "OPEN"}}, nil, true)
	said := "A bug.\n\n```fh-triage\nlabels: bug\nparent: none\ncomment:\nA plain bug.\n```"
	logs := newLogSink()
	opts := autopilotOptions(t, t.TempDir(), script{"default": []any{map[string]any{"say": said}}}, verdicts(t, "done"))
	opts.AutopilotInterval = time.Hour
	opts.Stderr = logs
	f := startFhWith(t, opts)
	c := f.authorisedClient()
	repo := githubRepo(t)
	f.addProject(c, repo)
	f.setAutopilot(c, repo, true)
	wantIn(t, nextReason(t, logs, repo, autopilot.ReasonTriageProposal), "kind=waiting", "ticket=1")

	// A Spec moves to Next: the Project waits at Roadmap candidates too.
	g.setIssues([]ghIssue{
		{Number: 1, Title: "A plain bug", State: "OPEN"},
		{Number: 5, Title: "Search", State: "OPEN", Labels: []string{"spec", "roadmap:next"}},
	})
	boardRefresh(t, f, c, repo)
	wantIn(t, nextReason(t, logs, repo, autopilot.ReasonRoadmapCandidates), "kind=waiting", "candidates=5")

	// Two more status rounds, each made by a Project added: the second
	// Project's line comes once the round before it ended.
	for range 2 {
		other := candidatesRepo(t)
		f.addProject(c, other)
		f.setAutopilot(c, other, true)
		nextReason(t, logs, other, autopilot.ReasonRoadmapCandidates)
	}

	var reasons []string
	for _, line := range statusLines(logs, "") {
		if field(line, "project") == repo {
			reasons = append(reasons, field(line, "reason"))
		}
	}
	if want := []string{string(autopilot.ReasonTriageProposal), string(autopilot.ReasonRoadmapCandidates)}; !reflect.DeepEqual(reasons, want) {
		t.Errorf("fh.log has the Project's own lines %q, want one for each Stop point: %q\n%s", reasons, want, logs.all())
	}
}

// nextReason waits for the next "autopilot status" line of project's own
// Stop point with reason, and returns it.
func nextReason(t *testing.T, logs *logSink, project string, reason autopilot.Reason) string {
	t.Helper()
	for {
		line := nextStatus(t, logs, "", "")
		if field(line, "project") == project && field(line, "reason") == string(reason) {
			return line
		}
	}
}
