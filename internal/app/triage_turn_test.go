package app_test

import (
	"reflect"
	"strings"
	"testing"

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
		if s.Feature == "" && s.Reason == autopilot.ReasonTriageProposal {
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
}
