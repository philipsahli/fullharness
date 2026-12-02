package app_test

import (
	"fmt"
	"strings"
	"testing"
)

// fh reads four things from text a person types on GitHub: an issue's
// parent, its blockers, the Ticket a PR belongs to, and a Spec's Roadmap
// group. Each table lists the written forms that count and prose that
// only looks like one. #430 and #432 were forms no test had: add a row
// here for every form a bug report names.
func TestGitHubTextFormsFhReads(t *testing.T) {
	t.Parallel()

	parents := []struct {
		body   string
		ticket bool // of Spec #1
	}{
		{"Part of #1", true},
		{"part of #1", true},
		{"Part of #1.", true},
		{"Part of #1. See ADR 0015.", true},
		{"Intro.\n\n- Part of #1", true},
		{"**Part of #1**", true},
		{"> Part of #1", true},
		{"## Parent\n\n#1", true},
		{"## parent\n#1", true},
		{"It also takes the first part of #1 (the permission half).", false},
		{"Next-step rule (part of #1; later)", false},
		{"Found while reviewing PR #9 (part of #1).", false},
		{"Not part of #1", false},
		{"See #1", false},
		{"## Parent\n\nNone. #1 is related.", false},
	}
	// #2 is an open Ticket of #1 and #3 a closed one.
	blockers := []struct {
		body string
		want string // blocker numbers, comma separated
	}{
		{"Blocked by: #2", "2"},
		{"Blocked by #2", "2"},
		{"**Blocked by:** #2, #3", "2,3"},
		{"blocked by: #2 (needs #3 first)", "2"},
		{"## Blocked by\n\n- #2\n\n## Notes\n\n- #3 is unrelated", "2"},
		{"### Blocked by\n* #3", "3"},
		{"This is not blocked by #2.", ""},
		{"Blocked by: nothing yet, maybe #2", ""},
		{"No blockers. See #2.", ""},
	}
	// %d is the Ticket's own number.
	prLinks := []struct {
		branch, body string
		linked       bool
	}{
		{"%d-form", "", true},
		{"pr-a", "Closes #%d", true},
		{"pr-b", "closes: #%d", true},
		{"pr-c", "Fixed #%d", true},
		{"pr-d", "Resolves #%d.", true},
		{"pr-e", "This will fix #%d", true},
		{"pr-f", "Related to #%d", false},
		{"pr-g", "Encloses #%d", false},
		{"pr-h", "Closes nothing. See #%d.", false},
	}
	groups := []struct {
		label   string // empty: no roadmap label
		group   string
		noGroup bool
	}{
		{"roadmap:now", "now", false},
		{"roadmap:Now", "now", false},
		{"Roadmap:NEXT", "next", false},
		{"roadmap:later", "later", false},
		{"", "later", true},
	}

	issues := []ghIssue{
		{Number: 1, Title: "Spec", State: "OPEN", Labels: []string{"spec"}},
		{Number: 2, Title: "Open", State: "OPEN", Labels: []string{"ready-for-agent"}, Parent: 1},
		{Number: 3, Title: "Closed", State: "CLOSED", Labels: []string{"ready-for-agent"}, Parent: 1},
	}
	var prs []map[string]any
	for i, r := range parents {
		issues = append(issues, ghIssue{Number: 100 + i, Title: "Parent form", State: "OPEN", Labels: []string{"needs-triage"}, Body: r.body})
	}
	for i, r := range blockers {
		issues = append(issues, ghIssue{Number: 200 + i, Title: "Blocker form", State: "OPEN", Labels: []string{"ready-for-agent"}, Parent: 1, Body: r.body})
	}
	for i, r := range prLinks {
		n := 300 + i
		issues = append(issues, ghIssue{Number: n, Title: "PR form", State: "OPEN", Labels: []string{"ready-for-agent"}, Parent: 1})
		pr := map[string]any{"number": 900 + i, "headRefName": r.branch, "body": r.body, "state": "OPEN"}
		for _, k := range []string{"headRefName", "body"} {
			if s := pr[k].(string); strings.Contains(s, "%d") {
				pr[k] = fmt.Sprintf(s, n)
			}
		}
		prs = append(prs, pr)
	}
	for i, r := range groups {
		labels := []string{"spec"}
		if r.label != "" {
			labels = append(labels, r.label)
		}
		issues = append(issues, ghIssue{Number: 400 + i, Title: "Group form", State: "OPEN", Labels: labels})
	}

	repo := githubRepo(t)
	fakeGh(t, issues, prs, true)
	f := startFh(t, t.TempDir())
	c := f.authorisedClient()
	f.addProject(c, repo)
	spec := featureByID(t, f.board(c, repo), "1")
	tickets := map[string]map[string]any{}
	for _, tk := range objects(t, spec, "tickets") {
		tickets[tk["number"].(string)] = tk
	}

	for i, r := range parents {
		if _, got := tickets[fmt.Sprint(100+i)]; got != r.ticket {
			t.Errorf("body %q: Ticket of #1 = %v, want %v", r.body, got, r.ticket)
		}
	}
	for i, r := range blockers {
		var got []string
		for _, b := range objects(t, tickets[fmt.Sprint(200+i)], "blockers") {
			got = append(got, b["number"].(string))
		}
		if strings.Join(got, ",") != r.want {
			t.Errorf("body %q: blockers = %v, want %q", r.body, got, r.want)
		}
	}
	for i, r := range prLinks {
		if got := len(objects(t, tickets[fmt.Sprint(300+i)], "prs")) == 1; got != r.linked {
			t.Errorf("PR on branch %q with body %q: on its Ticket = %v, want %v", r.branch, r.body, got, r.linked)
		}
	}
	onRoadmap := map[string]string{}
	for _, ft := range f.roadmap(c).Features {
		onRoadmap[ft.ID] = fmt.Sprintf("%s noGroup=%v", ft.Roadmap, ft.NoGroup)
	}
	for i, r := range groups {
		want := fmt.Sprintf("%s noGroup=%v", r.group, r.noGroup)
		if got := onRoadmap[fmt.Sprint(400+i)]; got != want {
			t.Errorf("label %q: Roadmap shows %q, want %q", r.label, got, want)
		}
	}
}
