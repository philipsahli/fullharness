package app_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/philipsahli/fullharness/internal/app"
)

// ghIssue is one issue as fh's GraphQL query returns it.
type ghIssue struct {
	Number    int    `json:"number"`
	Title     string `json:"title"`
	State     string `json:"state"`
	Body      string `json:"body"`
	Labels    []string
	Parent    int
	SubIssues []int
	BlockedBy map[int]string // number → state
	// BlockedByRepo puts a blocker in another repository ("owner/repo");
	// a blocker not listed is in someone/shop, as githubRepo's origin.
	BlockedByRepo map[int]string
}

func (i ghIssue) node() map[string]any {
	labels := []any{}
	for _, l := range i.Labels {
		labels = append(labels, map[string]any{"name": l})
	}
	subs := []any{}
	for _, n := range i.SubIssues {
		subs = append(subs, map[string]any{"number": n})
	}
	blocked := []any{}
	for n, st := range i.BlockedBy {
		repo := "someone/shop"
		if r, ok := i.BlockedByRepo[n]; ok {
			repo = r
		}
		blocked = append(blocked, map[string]any{"number": n, "state": st,
			"repository": map[string]any{"nameWithOwner": repo}})
	}
	var parent any
	if i.Parent != 0 {
		parent = map[string]any{"number": i.Parent}
	}
	return map[string]any{"number": i.Number, "title": i.Title, "state": i.State, "body": i.Body,
		"labels": map[string]any{"nodes": labels}, "parent": parent,
		"subIssues": map[string]any{"nodes": subs}, "blockedBy": map[string]any{"nodes": blocked}}
}

// fakeGh is the gh of this test's linked repos (linkFakeGh). It answers fh's GraphQL query with
// issues, `pr list --state all --limit 500` with prs, and `auth status`
// with authOK. It returns a function that counts the GraphQL calls.
func fakeGh(t *testing.T, issues []ghIssue, prs []map[string]any, authOK bool) func() int {
	t.Helper()
	calls, _, _ := fakeGhLogged(t, issues, prs, authOK)
	return calls
}

// fakeGhLogged is fakeGh that also returns the gh commands it didn't
// expect, such as a merge or an issue edit, one per line, and a function
// that replaces the PRs `pr list` answers with.
func fakeGhLogged(t *testing.T, issues []ghIssue, prs []map[string]any, authOK bool) (calls func() int, unexpected func() string, setPRs func([]map[string]any)) {
	t.Helper()
	g := newFakeGh(t, issues, prs, authOK)
	return g.graphqlCalls, g.unexpected, g.setPRs
}

// ghFake is the fake gh: what it was asked, and a way to change its PRs.
type ghFake struct {
	graphqlCalls func() int    // the GraphQL (issues) reads
	prListCalls  func() int    // the `pr list` reads
	unexpected   func() string // other commands, one per line
	setPRs       func([]map[string]any)
	// setIssues replaces the issues the GraphQL read answers with.
	setIssues func([]ghIssue)
	// failGraphql makes each GraphQL read fail, after it is counted, as a
	// GitHub outage would, until it is called with false.
	failGraphql func(bool)
	// hold makes each `pr list` wait, after it is counted, until release.
	hold, release func()
	// edits are the `issue edit` commands, one per line. afterEdit sets the
	// issues the next GraphQL read answers with once an edit ran, as GitHub
	// would show them; failEdits makes every edit fail with msg on stderr.
	edits     func() string
	afterEdit func([]ghIssue)
	failEdits func(msg string)
	// missingLabels makes an edit that adds one of labels fail the way gh
	// does for a label the repo lacks, until `label create` makes it.
	// labelsCreated are the `label create` commands, one per line.
	missingLabels func(labels ...string)
	labelsCreated func() string
	// setPRView sets what `pr view <n> --json files,body` answers for PR
	// n: its changed files and description (#226). prComments are the
	// `pr comment` commands, one per line.
	setPRView  func(n int, files []string, body string)
	prComments func() string
	// failPRView makes every `pr view` fail with msg on stderr (#739).
	// prViews counts the `pr view` commands that failed that way.
	failPRView func(msg string)
	prViews    func() int
	// issueComments are the `issue comment` commands, one per line (#225).
	issueComments func() string
	// setIssue sets what `api repos/{owner}/{repo}/issues/<n>` answers for
	// n (#255); a number without one gets GitHub's 404. issueCalls counts
	// those reads; failIssues makes each fail, as a GitHub outage would.
	setIssue   func(n int, v map[string]any)
	issueCalls func() int
	failIssues func()
	// merges are the `pr merge` commands, one per line (#290); unexpected
	// lists them too, so a test that doesn't merge still catches one.
	// failMerges makes every merge fail with msg on stderr. afterMerge sets
	// the issues and PRs gh answers with once a merge ran, as GitHub would.
	// setMergeMethods sets what `repo view` says the repo allows.
	merges          func() string
	failMerges      func(msg string)
	afterMerge      func(issues []ghIssue, prs []map[string]any)
	setMergeMethods func(squash, merge, rebase bool)
	// issueCloses are the `issue close` commands, one per line (#291); one
	// that ran before any `pr merge` starts with "before the merge: ".
	// unexpected lists them too.
	// failIssueCloses makes every close fail with msg on stderr.
	// afterClose sets the issues gh answers with once a close ran.
	issueCloses     func() string
	failIssueCloses func(msg string)
	// failReadsAfterClose makes every issue read fail once a close ran.
	failReadsAfterClose func()
	afterClose          func([]ghIssue)
	// issueReopens are the `issue reopen` commands, one per line (#297).
	// failIssueReopens makes every reopen fail with msg on stderr;
	// afterReopen sets the issues gh answers with once a reopen ran.
	issueReopens     func() string
	failIssueReopens func(msg string)
	afterReopen      func([]ghIssue)
	// branchUpdates are the `pr update-branch` commands, one per line
	// (#293); unexpected lists them too. failBranchUpdates makes every one
	// fail with msg on stderr; afterBranchUpdate sets the PRs gh answers
	// with once one ran.
	branchUpdates     func() string
	failBranchUpdates func(msg string)
	afterBranchUpdate func(prs []map[string]any)
	// failAuth makes `auth status` fail with msg on stderr, as gh does
	// when it can't reach GitHub or its token is bad (#719).
	failAuth func(msg string)
	// beOldGh makes gh refuse `--active` as gh before 2.57 does.
	beOldGh func()
}

// newFakeGh writes this test's fake gh. gh runs it in the repos linkFakeGh
// linked; githubRepo links its repo.
func newFakeGh(t *testing.T, issues []ghIssue, prs []map[string]any, authOK bool) ghFake {
	t.Helper()
	dir := fakeGhDir(t)
	write := func(name string, v any) {
		b, err := json.Marshal(v)
		if err != nil {
			t.Fatal(err)
		}
		writeFile(t, filepath.Join(dir, name), string(b))
	}
	write("issues.json", issuesPage(issues))
	if prs == nil {
		prs = []map[string]any{}
	}
	write("prs.json", prs)
	auth := "0"
	if !authOK {
		auth = "1"
	}
	callsFile := filepath.Join(dir, "graphql-calls")
	unexpectedFile := filepath.Join(dir, "unexpected")
	prCallsFile := filepath.Join(dir, "pr-calls")
	gate := filepath.Join(dir, "gate")
	graphqlFails := filepath.Join(dir, "graphql-fails")
	editsFile := filepath.Join(dir, "edits")
	failFile := filepath.Join(dir, "edit-fails")
	after := filepath.Join(dir, "issues-after-edit.json")
	missing := filepath.Join(dir, "missing-labels")
	created := filepath.Join(dir, "labels-created")
	commentsFile := filepath.Join(dir, "pr-comments")
	issueCommentsFile := filepath.Join(dir, "issue-comments")
	issueCallsFile := filepath.Join(dir, "issue-calls")
	issueFails := filepath.Join(dir, "issue-fails")
	mergesFile := filepath.Join(dir, "merges")
	mergeFails := filepath.Join(dir, "merge-fails")
	closesFile := filepath.Join(dir, "issue-closes")
	closeFails := filepath.Join(dir, "issue-close-fails")
	readsFailAfterClose := filepath.Join(dir, "reads-fail-after-close")
	reopensFile := filepath.Join(dir, "issue-reopens")
	reopenFails := filepath.Join(dir, "issue-reopen-fails")
	updatesFile := filepath.Join(dir, "branch-updates")
	updateFails := filepath.Join(dir, "branch-update-fails")
	authFails := filepath.Join(dir, "auth-fails")
	oldGh := filepath.Join(dir, "old-gh")
	viewFails := filepath.Join(dir, "pr-view-fails")
	viewsFile := filepath.Join(dir, "pr-view-calls")
	write("repo.json", map[string]bool{"squashMergeAllowed": true, "mergeCommitAllowed": true, "rebaseMergeAllowed": true})
	script := "#!/bin/sh\ncase \"$*\" in\n" +
		// Only github.com's active account is checked: another account
		// or host that fails must not fail the board (#719). gh before
		// 2.57 has no --active. A check of every host is unexpected.
		"  \"auth status --active --hostname github.com\"|\"auth status --hostname github.com\")\n" +
		"    case \"$*\" in *--active*) if [ -f \"" + oldGh + "\" ]; then printf 'unknown flag: --active\\n\\nUsage:  gh auth status [flags]\\n' >&2; exit 1; fi ;; esac\n" +
		"    if [ -f \"" + authFails + "\" ]; then cat \"" + authFails + "\" >&2; exit 1; fi\n" +
		"    [ " + auth + " = 0 ] || echo 'You are not logged into any GitHub hosts' >&2; exit " + auth + " ;;\n" +
		"  *graphql*) echo x >> \"" + callsFile + "\"\n" +
		"    if [ -f \"" + graphqlFails + "\" ]; then echo 'gh: Server Error (HTTP 502)' >&2; exit 1; fi\n" +
		"    cat \"" + dir + "/issues.json\" ;;\n" +
		"  \"issue edit \"*) echo \"$*\" >> \"" + editsFile + "\"\n" +
		"    if [ -f \"" + failFile + "\" ]; then cat \"" + failFile + "\" >&2; exit 1; fi\n" +
		"    if [ -f \"" + missing + "\" ]; then while read -r l; do case \"$* \" in *\"--add-label $l \"*) echo \"could not add label: '$l' not found\" >&2; exit 1 ;; esac; done < \"" + missing + "\"; fi\n" +
		"    if [ -f \"" + after + "\" ]; then mv \"" + after + "\" \"" + dir + "/issues.json\"; fi ;;\n" +
		"  \"label create \"*) echo \"$*\" >> \"" + created + "\"\n" +
		"    if [ -f \"" + missing + "\" ]; then grep -vxF \"$3\" \"" + missing + "\" > \"" + missing + ".new\"; mv \"" + missing + ".new\" \"" + missing + "\"; fi ;;\n" +
		"  \"pr view \"*) if [ -f \"" + viewFails + "\" ]; then echo x >> \"" + viewsFile + "\"; cat \"" + viewFails + "\" >&2; exit 1; fi\n" +
		"    if [ -f \"" + dir + "/pr-$3.json\" ]; then cat \"" + dir + "/pr-$3.json\"; else echo '{\"files\":[],\"body\":\"\"}'; fi ;;\n" +
		"  \"pr comment \"*) echo \"$*\" >> \"" + commentsFile + "\" ;;\n" +
		"  \"repo view \"*) cat \"" + dir + "/repo.json\" ;;\n" +
		"  \"pr merge \"*) echo \"$*\" >> \"" + mergesFile + "\"\n" +
		"    if [ -f \"" + mergeFails + "\" ]; then cat \"" + mergeFails + "\" >&2; exit 1; fi\n" +
		"    if [ -f \"" + dir + "/issues-after-merge.json\" ]; then mv \"" + dir + "/issues-after-merge.json\" \"" + dir + "/issues.json\"; fi\n" +
		"    if [ -f \"" + dir + "/prs-after-merge.json\" ]; then mv \"" + dir + "/prs-after-merge.json\" \"" + dir + "/prs.json\"; fi ;;\n" +
		"  \"pr update-branch \"*) echo \"$*\" >> \"" + updatesFile + "\"\n" +
		"    if [ -f \"" + updateFails + "\" ]; then cat \"" + updateFails + "\" >&2; exit 1; fi\n" +
		"    if [ -f \"" + dir + "/prs-after-update.json\" ]; then mv \"" + dir + "/prs-after-update.json\" \"" + dir + "/prs.json\"; fi ;;\n" +
		"  \"issue close \"*) if [ -f \"" + mergesFile + "\" ]; then echo \"$*\" >> \"" + closesFile + "\"; else echo \"before the merge: $*\" >> \"" + closesFile + "\"; fi\n" +
		"    if [ -f \"" + closeFails + "\" ]; then cat \"" + closeFails + "\" >&2; exit 1; fi\n" +
		"    if [ -f \"" + readsFailAfterClose + "\" ]; then touch \"" + graphqlFails + "\"; fi\n" +
		"    if [ -f \"" + dir + "/issues-after-close.json\" ]; then mv \"" + dir + "/issues-after-close.json\" \"" + dir + "/issues.json\"; fi ;;\n" +
		"  \"issue reopen \"*) echo \"$*\" >> \"" + reopensFile + "\"\n" +
		"    if [ -f \"" + reopenFails + "\" ]; then cat \"" + reopenFails + "\" >&2; exit 1; fi\n" +
		"    if [ -f \"" + dir + "/issues-after-reopen.json\" ]; then mv \"" + dir + "/issues-after-reopen.json\" \"" + dir + "/issues.json\"; fi ;;\n" +
		"  \"issue comment \"*) echo \"$*\" >> \"" + issueCommentsFile + "\" ;;\n" +
		"  \"api repos/\"*) echo x >> \"" + issueCallsFile + "\"; n=\"${2##*/}\"\n" +
		"    if [ -f \"" + issueFails + "\" ]; then echo 'gh: Server Error (HTTP 502)' >&2; exit 1; fi\n" +
		"    if [ -f \"" + dir + "/issue-$n.json\" ]; then cat \"" + dir + "/issue-$n.json\"; else echo '{\"message\":\"Not Found\"}'; echo 'gh: Not Found (HTTP 404)' >&2; exit 1; fi ;;\n" +
		"  *\"pr list --state all --limit 500 \"*) echo x >> \"" + prCallsFile + "\"; while [ -f \"" + gate + "\" ]; do sleep 0.02; done; cat \"" + dir + "/prs.json\" ;;\n" +
		"  *) echo \"$*\" >> \"" + unexpectedFile + "\"; echo \"fake gh: unexpected $*\" >&2; exit 2 ;;\n" +
		"esac\n"
	bin := filepath.Join(dir, "bin")
	if err := os.MkdirAll(bin, 0o755); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(bin, "gh"), script)
	if err := os.Chmod(filepath.Join(bin, "gh"), 0o755); err != nil {
		t.Fatal(err)
	}
	count := func(file string) func() int {
		return func() int {
			b, _ := os.ReadFile(file) // no file yet means no calls
			return strings.Count(string(b), "x")
		}
	}
	return ghFake{
		graphqlCalls: count(callsFile),
		prListCalls:  count(prCallsFile),
		unexpected: func() string {
			b, _ := os.ReadFile(unexpectedFile) // no file yet means none
			m, _ := os.ReadFile(mergesFile)     // no file yet means none
			c, _ := os.ReadFile(closesFile)     // no file yet means none
			u, _ := os.ReadFile(updatesFile)    // no file yet means none
			return string(b) + string(m) + string(c) + string(u)
		},
		branchUpdates: func() string {
			b, _ := os.ReadFile(updatesFile) // no file yet means none
			return string(b)
		},
		failBranchUpdates: func(msg string) { writeFile(t, updateFails, msg+"\n") },
		failAuth:          func(msg string) { writeFile(t, authFails, msg+"\n") },
		failPRView:        func(msg string) { writeFile(t, viewFails, msg+"\n") },
		prViews:           count(viewsFile),
		beOldGh:           func() { writeFile(t, oldGh, "") },
		afterBranchUpdate: func(prs []map[string]any) { write("prs-after-update.json", prs) },
		merges: func() string {
			b, _ := os.ReadFile(mergesFile) // no file yet means none
			return string(b)
		},
		failMerges: func(msg string) { writeFile(t, mergeFails, msg+"\n") },
		issueCloses: func() string {
			b, _ := os.ReadFile(closesFile) // no file yet means none
			return string(b)
		},
		failIssueCloses:     func(msg string) { writeFile(t, closeFails, msg+"\n") },
		failReadsAfterClose: func() { writeFile(t, readsFailAfterClose, "") },
		afterClose:          func(issues []ghIssue) { write("issues-after-close.json", issuesPage(issues)) },
		issueReopens: func() string {
			b, _ := os.ReadFile(reopensFile) // no file yet means none
			return string(b)
		},
		failIssueReopens: func(msg string) { writeFile(t, reopenFails, msg+"\n") },
		afterReopen:      func(issues []ghIssue) { write("issues-after-reopen.json", issuesPage(issues)) },
		afterMerge: func(issues []ghIssue, prs []map[string]any) {
			write("issues-after-merge.json", issuesPage(issues))
			write("prs-after-merge.json", prs)
		},
		setMergeMethods: func(squash, merge, rebase bool) {
			write("repo.json", map[string]bool{"squashMergeAllowed": squash, "mergeCommitAllowed": merge, "rebaseMergeAllowed": rebase})
		},
		setPRs:    func(prs []map[string]any) { write("prs.json", prs) },
		setIssues: func(issues []ghIssue) { write("issues.json", issuesPage(issues)) },
		failGraphql: func(fail bool) {
			if fail {
				writeFile(t, graphqlFails, "")
			} else if err := os.Remove(graphqlFails); err != nil && !os.IsNotExist(err) {
				t.Error(err)
			}
		},
		edits: func() string {
			b, _ := os.ReadFile(editsFile) // no file yet means no edits
			return string(b)
		},
		afterEdit: func(issues []ghIssue) { write("issues-after-edit.json", issuesPage(issues)) },
		failEdits: func(msg string) { writeFile(t, failFile, msg+"\n") },
		missingLabels: func(labels ...string) {
			writeFile(t, missing, strings.Join(labels, "\n")+"\n")
		},
		labelsCreated: func() string {
			b, _ := os.ReadFile(created) // no file yet means none
			return string(b)
		},
		setPRView: func(n int, files []string, body string) {
			fs := []map[string]any{}
			for _, f := range files {
				fs = append(fs, map[string]any{"path": f})
			}
			write(fmt.Sprintf("pr-%d.json", n), map[string]any{"files": fs, "body": body})
		},
		prComments: func() string {
			b, _ := os.ReadFile(commentsFile) // no file yet means none
			return string(b)
		},
		issueComments: func() string {
			b, _ := os.ReadFile(issueCommentsFile) // no file yet means none
			return string(b)
		},
		setIssue:   func(n int, v map[string]any) { write(fmt.Sprintf("issue-%d.json", n), v) },
		issueCalls: count(issueCallsFile),
		failIssues: func() { writeFile(t, issueFails, "") },
		hold:       func() { writeFile(t, gate, "") },
		release: func() {
			if err := os.Remove(gate); err != nil && !os.IsNotExist(err) {
				t.Error(err)
			}
		},
	}
}

// issuesPage is issues as one page of fh's GraphQL read.
func issuesPage(issues []ghIssue) []any {
	nodes := []any{}
	for _, i := range issues {
		nodes = append(nodes, i.node())
	}
	return []any{map[string]any{"data": map[string]any{"repository": map[string]any{"issues": map[string]any{
		"nodes": nodes, "pageInfo": map[string]any{"hasNextPage": false, "endCursor": nil}}}}}}
}

func githubRepo(t *testing.T) string {
	t.Helper()
	repo := realPath(t, newRepo(t, t.TempDir(), "shop"))
	git(t, repo, "remote", "add", "origin", "git@github.com:someone/shop.git")
	linkFakeGh(t, repo)
	return repo
}

func boardRefresh(t *testing.T, f *fh, c *http.Client, project string) map[string]any {
	t.Helper()
	resp, err := c.Get(f.origin() + "/api/board?refresh=1&project=" + url.QueryEscape(project))
	if err != nil {
		t.Fatal(err)
	}
	var b map[string]any
	if err := json.Unmarshal([]byte(readBody(t, resp)), &b); err != nil {
		t.Fatal(err)
	}
	return b
}

func TestAGitHubBoardPutsEachFeatureAtItsStage(t *testing.T) {
	t.Parallel()
	repo := githubRepo(t)
	git(t, repo, "checkout", "-q", "-b", "31-export")
	commitFile(t, repo, "export.go", "package main\n")
	git(t, repo, "checkout", "-q", "main")
	fakeGh(t, []ghIssue{
		{Number: 10, Title: "Spec: Login", State: "OPEN", Labels: []string{"ready-for-agent"}, SubIssues: []int{11, 12, 13}},
		{Number: 11, Title: "Form", State: "CLOSED", Labels: []string{"ready-for-agent"}, Parent: 10},
		{Number: 12, Title: "Cookie", State: "OPEN", Labels: []string{"ready-for-agent"}, Parent: 10, BlockedBy: map[int]string{11: "CLOSED"}},
		{Number: 13, Title: "SSO", State: "OPEN", Labels: []string{"needs-triage"}, Parent: 10, Body: "Blocked by: #12"},
		{Number: 20, Title: "Search", State: "OPEN", SubIssues: []int{21}},
		{Number: 21, Title: "Index", State: "OPEN", Labels: []string{"ready-for-agent"}, Parent: 20},
		{Number: 22, Title: "Ranking", State: "OPEN", Labels: []string{"ready-for-agent"}, Body: "## Parent\n\n#20\n\nRank results."},
		{Number: 30, Title: "Export", State: "OPEN", SubIssues: []int{31}},
		{Number: 31, Title: "CSV", State: "OPEN", Labels: []string{"ready-for-agent"}, Parent: 30},
		{Number: 40, Title: "Billing", State: "CLOSED", SubIssues: []int{41}},
		{Number: 41, Title: "Invoice", State: "OPEN", Parent: 40},
		{Number: 50, Title: "Audit log", State: "OPEN", Labels: []string{"ready-for-agent"}},
		{Number: 60, Title: "Explore caching", State: "OPEN", Labels: []string{"wayfinder:map"}, SubIssues: []int{61}},
		{Number: 61, Title: "Measure", State: "OPEN", Labels: []string{"wayfinder:research"}, Parent: 60},
		{Number: 70, Title: "A plain bug", State: "OPEN", Labels: []string{"needs-triage"}},
	}, []map[string]any{
		{"number": 100, "headRefName": "21-index", "body": "Adds the index", "state": "OPEN"},
		{"number": 101, "headRefName": "ranking", "body": "Ranks results.\n\ncloses #22", "state": "OPEN"},
	}, true)
	f := startFh(t, t.TempDir())
	c := f.authorisedClient()
	f.addProject(c, repo)

	b := f.board(c, repo)

	if b["tracker"] != "github" {
		t.Fatalf("tracker = %v, want github (note %v)", b["tracker"], b["note"])
	}
	for id, stage := range map[string]string{"10": "tickets", "20": "review", "30": "implementing", "40": "shipped", "50": "spec"} {
		if got := featureByID(t, b, id)["stage"]; got != stage {
			t.Errorf("feature #%s at %v, want %s", id, got, stage)
		}
	}
	if n := len(objects(t, b, "features")); n != 5 {
		t.Errorf("got %d features, want 5 (no Wayfinder map, no plain issue)", n)
	}
	login := featureByID(t, b, "10")
	if tk := ticketByNumber(t, login, "12"); tk["startable"] != true {
		t.Errorf("#12 = %v, want Startable (its blocker #11 is closed)", tk)
	}
	if tk := ticketByNumber(t, login, "13"); tk["startable"] != false || !strings.Contains(asJSON(tk["blockers"]), `"number":"12"`) {
		t.Errorf("#13 = %v, want blocked by #12 from its body line", tk)
	}
	search := featureByID(t, b, "20")
	if s := ticketByNumber(t, search, "21")["stage"]; s != "review" {
		t.Errorf("#21 = %v, want review (PR from branch 21-index)", s)
	}
	if s := ticketByNumber(t, search, "22")["stage"]; s != "review" {
		t.Errorf("#22 = %v, want review (PR body closes #22; ticket by ## Parent)", s)
	}
}

var loginIssues = []ghIssue{
	{Number: 10, Title: "Spec: Login", State: "OPEN", Labels: []string{"ready-for-agent"}, SubIssues: []int{11, 12}},
	{Number: 11, Title: "Form", State: "OPEN", Labels: []string{"ready-for-agent"}, Parent: 10},
	{Number: 12, Title: "Cookie", State: "OPEN", Labels: []string{"ready-for-agent"}, Parent: 10, BlockedBy: map[int]string{11: "OPEN"}},
}

func TestAGitHubBoardLinksSpecTicketAndBlockerNumbersToTheirIssues(t *testing.T) {
	t.Parallel()
	repo := githubRepo(t)
	fakeGh(t, loginIssues, nil, true)
	f := startFh(t, t.TempDir())
	c := f.authorisedClient()
	f.addProject(c, repo)

	login := featureByID(t, f.board(c, repo), "10")

	issues := "https://github.com/someone/shop/issues/"
	if login["url"] != issues+"10" {
		t.Errorf("Spec url = %v, want %s10", login["url"], issues)
	}
	if got := ticketByNumber(t, login, "11")["url"]; got != issues+"11" {
		t.Errorf("Ticket #11 url = %v, want %s11", got, issues)
	}
	blockers := objects(t, ticketByNumber(t, login, "12"), "blockers")
	if len(blockers) != 1 || blockers[0]["url"] != issues+"11" {
		t.Errorf("#12 blockers = %v, want #11 with url %s11", blockers, issues)
	}
}

func TestABlockerInAnotherRepositoryOrUnknownGetsNoLink(t *testing.T) {
	t.Parallel()
	repo := githubRepo(t)
	fakeGh(t, []ghIssue{
		{Number: 10, Title: "Spec: Login", State: "OPEN", SubIssues: []int{11, 12}},
		// #7 in someone/auth is another issue than someone/shop#7.
		{Number: 11, Title: "Form", State: "OPEN", Parent: 10,
			BlockedBy: map[int]string{7: "OPEN"}, BlockedByRepo: map[int]string{7: "someone/auth"}},
		// #99 doesn't exist: the body line names an unknown issue.
		{Number: 12, Title: "Cookie", State: "OPEN", Parent: 10, Body: "Blocked by: #99"},
	}, nil, true)
	f := startFh(t, t.TempDir())
	c := f.authorisedClient()
	f.addProject(c, repo)

	login := featureByID(t, f.board(c, repo), "10")

	if got := asJSON(ticketByNumber(t, login, "11")["blockers"]); got != `[{"known":true,"number":"7","open":true}]` {
		t.Errorf("#11 blockers = %s, want #7 without a url", got)
	}
	if got := asJSON(ticketByNumber(t, login, "12")["blockers"]); got != `[{"known":false,"number":"99","open":true}]` {
		t.Errorf("#12 blockers = %s, want unknown #99 without a url", got)
	}
}

func TestAGitHubTrackerOnAGitLabRemoteGetsNoLinks(t *testing.T) {
	t.Parallel()
	repo := realPath(t, newRepo(t, t.TempDir(), "shop"))
	git(t, repo, "remote", "add", "origin", "git@gitlab.com:someone/shop.git")
	linkFakeGh(t, repo)
	// The tracker is GitHub by its doc, as the skills read it, but origin
	// isn't on github.com: fh can't say which repository the numbers are in.
	if err := os.MkdirAll(filepath.Join(repo, "docs", "agents"), 0o755); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(repo, "docs", "agents", "issue-tracker.md"), "# Issue tracker: GitHub\n")
	fakeGh(t, loginIssues, nil, true)
	f := startFh(t, t.TempDir())
	c := f.authorisedClient()
	f.addProject(c, repo)

	b := f.board(c, repo)

	if b["tracker"] != "github" {
		t.Fatalf("tracker = %v, want github (note %v)", b["tracker"], b["note"])
	}
	if len(objects(t, b, "features")) == 0 {
		t.Fatal("no features: the check below would pass for nothing")
	}
	if s := asJSON(b["features"]); strings.Contains(s, `"url"`) {
		t.Errorf("features carry urls on a GitLab remote: %s", s)
	}
}

func TestGitHubReadsAreCachedUntilRefresh(t *testing.T) {
	t.Parallel()
	repo := githubRepo(t)
	calls := fakeGh(t, []ghIssue{{Number: 1, Title: "Spec", State: "OPEN", Labels: []string{"ready-for-agent"}}}, nil, true)
	// The clock that ages the cache stands still, so the two reads are
	// within the cache time however long gh takes on a busy machine; past
	// it, fh would read gh again by itself and the count would be 3 (#266).
	port := 0
	f := startFhWith(t, app.Options{Dir: t.TempDir(), Port: &port, Now: (&testClock{t: time.Now()}).now})
	c := f.authorisedClient()
	f.addProject(c, repo)

	f.board(c, repo)
	f.board(c, repo) // a second tab, within the cache time
	if n := calls(); n != 1 {
		t.Fatalf("gh GraphQL calls = %d, want 1 for two reads in a row", n)
	}
	boardRefresh(t, f, c, repo)
	if n := calls(); n != 2 {
		t.Fatalf("gh GraphQL calls after Refresh = %d, want 2", n)
	}
}

func TestAMissingOrLoggedOutGhSaysWhatToDo(t *testing.T) {
	repo := githubRepo(t)
	fakeGh(t, nil, nil, false)
	f := startFh(t, t.TempDir())
	c := f.authorisedClient()
	f.addProject(c, repo)
	if note := f.board(c, repo)["note"]; !strings.Contains(note.(string), "gh auth login") {
		t.Errorf("logged out: note = %v, want gh auth login", note)
	}

	bin := t.TempDir()
	gitPath, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(gitPath, filepath.Join(bin, "git")); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin)
	if note := boardRefresh(t, f, c, repo)["note"]; !strings.Contains(note.(string), "brew install gh") {
		t.Errorf("no gh: note = %v, want brew install gh", note)
	}
}

// ghAuthFailure is what gh 2.105 prints on stderr for `auth status
// --active` when the account's check fails: headline, then gh's error.
// gh calls every failure but a dial timeout "invalid", and names a fix
// command, also when the cause is the network (#719).
func ghAuthFailure(headline, invalid, fix, errLine string) string {
	s := "github.com\n  X " + headline + "\n  - Active account: true\n"
	if invalid != "" {
		s += "  - The token in " + invalid + " is invalid.\n"
	}
	if fix != "" {
		s += "  - To re-authenticate, run: " + fix + "\n  - To forget about this account, run: gh auth logout -h github.com -u someone\n"
	}
	return s + "  - Error: " + errLine
}

// A gh that can't reach GitHub, as fh.app's gh without the shell's
// https_proxy (#719), is not "not logged in": the note gives gh's error,
// not the fix command gh prints for a bad token. A bad token gets gh's fix.
// The texts are gh 2.105's, from runs with a bad https_proxy, a bad
// GH_TOKEN, and a keyring token.
func TestAGhThatCannotReachGitHubSaysWhatHappened(t *testing.T) {
	t.Parallel()
	keyring := "Failed to log in to github.com account someone (keyring)"
	for _, tc := range []struct {
		name, stderr string
		want         []string // in the note
	}{
		{"dial timeout", ghAuthFailure("Timeout trying to log in to github.com account someone (keyring)", "", "",
			`Get "https://api.github.com/": dial tcp 192.0.2.1:443: i/o timeout`),
			[]string{"Couldn't read GitHub", "dial tcp 192.0.2.1:443: i/o timeout"}},
		{"proxy refused", ghAuthFailure(keyring, "keyring", "gh auth refresh -h github.com",
			`Get "https://api.github.com/": proxyconnect tcp: dial tcp 127.0.0.1:1: connect: connection refused`),
			[]string{"Couldn't read GitHub", "connection refused"}},
		{"proxy host unknown", ghAuthFailure(keyring, "keyring", "gh auth login -h github.com",
			`Get "https://api.github.com/": proxyconnect tcp: dial tcp: lookup proxy.invalid: no such host`),
			[]string{"Couldn't read GitHub", "no such host"}},
		{"TLS", ghAuthFailure(keyring, "keyring", "gh auth refresh -h github.com",
			`Get "https://api.github.com/": net/http: TLS handshake timeout`),
			[]string{"Couldn't read GitHub", "TLS handshake timeout"}},
		{"refreshable bad token", ghAuthFailure(keyring, "keyring", "gh auth refresh -h github.com",
			`non-200 OK status code: 401 Unauthorized body: "{\"message\": \"Bad credentials\"}"`),
			[]string{"run `gh auth refresh -h github.com`"}},
		{"bad token", ghAuthFailure(keyring, "keyring", "gh auth login -h github.com",
			`non-200 OK status code: 401 Unauthorized body: "{\"message\": \"Bad credentials\"}"`),
			[]string{"run `gh auth login -h github.com`"}},
		{"bad GH_TOKEN", ghAuthFailure("Failed to log in to github.com using token (GH_TOKEN)", "GH_TOKEN", "",
			`non-200 OK status code: 401 Unauthorized body: "{\"message\": \"Bad credentials\"}"`),
			[]string{"The token in GH_TOKEN is invalid"}},
		// gh calls any failed check "invalid", a GitHub outage too.
		{"GitHub outage", ghAuthFailure(keyring, "keyring", "gh auth refresh -h github.com",
			`non-200 OK status code: 502 Bad Gateway body: ""`),
			[]string{"Couldn't read GitHub", "502 Bad Gateway"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			repo := githubRepo(t)
			g := newFakeGh(t, nil, nil, true)
			g.failAuth(tc.stderr)
			f := startFh(t, t.TempDir())
			c := f.authorisedClient()
			f.addProject(c, repo)

			note, _ := f.board(c, repo)["note"].(string)
			for _, w := range tc.want {
				if !strings.Contains(note, w) {
					t.Errorf("note = %q, want %q in it", note, w)
				}
			}
			if strings.HasPrefix(note, "Couldn't read GitHub") && (strings.Contains(note, "gh auth refresh") || strings.Contains(note, "gh auth login")) {
				t.Errorf("note = %q names a gh auth command for a network failure", note)
			}
		})
	}
}

// fh.log says why a board read failed, once while it fails the same way:
// a new dial address is the same failure.
func TestAFailedBoardReadIsOneLineInTheLog(t *testing.T) {
	t.Parallel()
	repo := githubRepo(t)
	g := newFakeGh(t, nil, nil, true)
	timeout := func(ip string) string {
		return ghAuthFailure("Timeout trying to log in to github.com account someone (keyring)", "", "",
			`Get "https://api.github.com/": dial tcp `+ip+`:443: i/o timeout`)
	}
	g.failAuth(timeout("192.0.2.1"))
	f := startFh(t, t.TempDir())
	c := f.authorisedClient()
	f.addProject(c, repo)

	f.board(c, repo)
	// Another address, IPv6, and a read error that names the local port.
	for _, addr := range []string{"192.0.2.2:443", "[2001:db8::1]:443", "10.0.0.5:52344->192.0.2.3:443"} {
		g.failAuth(ghAuthFailure("Timeout trying to log in to github.com account someone (keyring)", "", "",
			`Get "https://api.github.com/": dial tcp `+addr+`: i/o timeout`))
		boardRefresh(t, f, c, repo)
	}
	log := readFile(t, filepath.Join(f.opts.Dir, "fh.log"))
	if n := strings.Count(log, "board read failed"); n != 1 || !strings.Contains(log, "i/o timeout") {
		t.Errorf("fh.log has %d \"board read failed\" lines, want 1 with gh's timeout:\n%s", n, log)
	}
}

// gh before 2.57 has no `auth status --active`; fh checks it without.
func TestAnOldGhWithoutActiveStillReadsTheBoard(t *testing.T) {
	t.Parallel()
	repo := githubRepo(t)
	g := newFakeGh(t, []ghIssue{{Number: 1, Title: "Login", State: "OPEN", Labels: []string{"ready-for-agent"}}}, nil, true)
	g.beOldGh()
	f := startFh(t, t.TempDir())
	c := f.authorisedClient()
	f.addProject(c, repo)

	if note, _ := f.board(c, repo)["note"].(string); strings.Contains(note, "gh") || strings.Contains(note, "GitHub:") {
		t.Errorf("note = %q, want no gh failure", note)
	}
	if n := g.graphqlCalls(); n != 1 {
		t.Errorf("gh GraphQL calls = %d, want 1: the issues were read", n)
	}
}

func TestALocalProjectWithAGitHubRemoteGetsItsPRs(t *testing.T) {
	t.Parallel()
	repo := githubRepo(t)
	scratch(t, repo, "login/spec.md", "# Login\n")
	scratch(t, repo, "login/issues/01-form.md", ticket("01", "Login form", "ready-for-agent", "None"))
	fakeGh(t, nil, []map[string]any{{"number": 7, "headRefName": "1-form", "body": "", "state": "OPEN", "url": "https://github.com/someone/shop/pull/7"}}, true)
	f := startFh(t, t.TempDir())
	c := f.authorisedClient()
	f.addProject(c, repo)

	login := featureByID(t, f.board(c, repo), "login")

	if s := ticketByNumber(t, login, "01")["stage"]; s != "review" {
		t.Errorf("01 = %v, want review (open PR from branch 1-form)", s)
	}
	if got := asJSON(ticketByNumber(t, login, "01")["prs"]); got != `[{"checks":"","number":7,"state":"open","url":"https://github.com/someone/shop/pull/7"}]` {
		t.Errorf("01 prs = %s, want PR #7, open, no checks", got)
	}
}

func TestGitHubBlockersParentsAndPRLinksInEveryWrittenForm(t *testing.T) {
	t.Parallel()
	repo := githubRepo(t)
	fakeGh(t, []ghIssue{
		{Number: 1, Title: "Spec", State: "OPEN", Labels: []string{"ready-for-agent"}},
		{Number: 2, Title: "Native open blocker", State: "OPEN", Labels: []string{"ready-for-agent"}, Parent: 1, BlockedBy: map[int]string{3: "OPEN"}},
		{Number: 3, Title: "Part of", State: "OPEN", Labels: []string{"ready-for-agent"}, Body: "Part of #1"},
		{Number: 4, Title: "Section blockers", State: "OPEN", Labels: []string{"ready-for-agent"}, Parent: 1,
			Body: "## Blocked by\n\n- #3 (needs #9 first)\n- #5\n\n## Notes\n\n#7 is unrelated"},
		{Number: 5, Title: "Done", State: "CLOSED", Labels: []string{"ready-for-agent"}, Parent: 1},
		{Number: 6, Title: "Linked by body", State: "OPEN", Labels: []string{"ready-for-agent"}, Parent: 1},
	}, []map[string]any{{"number": 9, "headRefName": "3-part", "body": "Closes: #6", "state": "OPEN"}}, true)
	f := startFh(t, t.TempDir())
	c := f.authorisedClient()
	f.addProject(c, repo)

	spec := featureByID(t, f.board(c, repo), "1")

	if tk := ticketByNumber(t, spec, "2"); tk["startable"] != false {
		t.Errorf("#2 = %v, want blocked by open #3 (native)", tk)
	}
	if s := ticketByNumber(t, spec, "3")["stage"]; s != "review" {
		t.Errorf("#3 (Part of #1) = %v, want review via branch 3-part", s)
	}
	if got := asJSON(ticketByNumber(t, spec, "4")["blockers"]); got != `[{"known":true,"number":"3","open":true,"url":"https://github.com/someone/shop/issues/3"},{"known":true,"number":"5","open":false,"url":"https://github.com/someone/shop/issues/5"}]` {
		t.Errorf("#4 blockers = %s, want #3 (open) and #5 (closed) from the section", got)
	}
	if s := ticketByNumber(t, spec, "6")["stage"]; s != "review" {
		t.Errorf("#6 = %v, want review: the PR on branch 3-part also says Closes: #6", s)
	}
}

func TestClosedIssuesWithoutTicketsAreLeftOff(t *testing.T) {
	t.Parallel()
	repo := githubRepo(t)
	fakeGh(t, []ghIssue{
		{Number: 1, Title: "Old chore", State: "CLOSED", Labels: []string{"ready-for-agent"}},
		{Number: 2, Title: "Shipped spec", State: "CLOSED", SubIssues: []int{3}},
		{Number: 3, Title: "Its ticket", State: "CLOSED", Labels: []string{"ready-for-agent"}, Parent: 2},
		{Number: 4, Title: "Open spec", State: "OPEN", Labels: []string{"ready-for-agent"}},
	}, nil, true)
	f := startFh(t, t.TempDir())
	c := f.authorisedClient()
	f.addProject(c, repo)

	b := f.board(c, repo)

	if ids := joined(t, b, "features", "id"); ids != "2,4" {
		t.Errorf("features = %v, want 2 (closed with Tickets) and 4 (open), not 1", ids)
	}
}

func TestAnEmptyBoardSaysHowToStart(t *testing.T) {
	t.Parallel()
	fakeGh(t, nil, nil, true)
	f := startFh(t, t.TempDir())
	c := f.authorisedClient()

	gh := githubRepo(t)
	f.addProject(c, gh)
	if note, _ := f.board(c, gh)["note"].(string); !strings.Contains(note, "No Specs in GitHub yet") || !strings.Contains(note, "/to-spec") {
		t.Errorf("GitHub, no issues: note = %q, want a hint to run /to-spec", note)
	}

	local := realPath(t, newRepo(t, t.TempDir(), "notes"))
	if err := os.MkdirAll(filepath.Join(local, ".scratch"), 0o755); err != nil {
		t.Fatal(err)
	}
	f.addProject(c, local)
	if note, _ := f.board(c, local)["note"].(string); !strings.Contains(note, "No Specs in .scratch yet") {
		t.Errorf("empty .scratch: note = %q, want a hint to run /to-spec", note)
	}
}

func TestATicketAlreadyInProgressIsNotStartable(t *testing.T) {
	t.Parallel()
	repo := githubRepo(t)
	git(t, repo, "checkout", "-q", "-b", "3-work")
	commitFile(t, repo, "w.go", "package main\n")
	git(t, repo, "checkout", "-q", "main")
	fakeGh(t, []ghIssue{
		{Number: 1, Title: "Spec", State: "OPEN", SubIssues: []int{2, 3, 4}},
		{Number: 2, Title: "In review", State: "OPEN", Labels: []string{"ready-for-agent"}, Parent: 1},
		{Number: 3, Title: "Implementing", State: "OPEN", Labels: []string{"ready-for-agent"}, Parent: 1},
		{Number: 4, Title: "Not started", State: "OPEN", Labels: []string{"ready-for-agent"}, Parent: 1},
	}, []map[string]any{{"number": 9, "headRefName": "2-review", "body": "", "state": "OPEN"}}, true)
	f := startFh(t, t.TempDir())
	c := f.authorisedClient()
	f.addProject(c, repo)

	spec := featureByID(t, f.board(c, repo), "1")

	for n, want := range map[string]bool{"2": false, "3": false, "4": true} {
		if got := ticketByNumber(t, spec, n)["startable"]; got != want {
			t.Errorf("#%s startable = %v, want %v", n, got, want)
		}
	}
}

func TestOpenIssuesTheFactoryCantPlaceAreUntriaged(t *testing.T) {
	t.Parallel()
	repo := githubRepo(t)
	fakeGh(t, []ghIssue{
		{Number: 10, Title: "Spec: Login", State: "OPEN", Labels: []string{"ready-for-agent"}, SubIssues: []int{11}},
		{Number: 11, Title: "Form", State: "OPEN", Labels: []string{"ready-for-agent"}, Parent: 10},
		{Number: 20, Title: "A plain bug", State: "OPEN", Labels: []string{"needs-triage", "bug"}},
		{Number: 21, Title: "Old one-off", State: "CLOSED", Labels: []string{"needs-triage"}},
		{Number: 22, Title: "Idea: dark mode", State: "OPEN"},
		{Number: 23, Title: "Explore caching", State: "OPEN", Labels: []string{"wayfinder:map"}},
	}, nil, true)
	f := startFh(t, t.TempDir())
	c := f.authorisedClient()
	f.addProject(c, repo)

	b := f.board(c, repo)

	want := `[{"labels":[],"number":"22","ref":"#22","title":"Idea: dark mode","url":"https://github.com/someone/shop/issues/22"},` +
		`{"labels":["needs-triage","bug"],"number":"20","ref":"#20","title":"A plain bug","url":"https://github.com/someone/shop/issues/20"}]`
	if got := asJSON(b["untriaged"]); got != want {
		t.Errorf("untriaged = %s\nwant %s (newest first; no closed one-off, no wayfinder)", got, want)
	}
	if ids := joined(t, b, "features", "id"); ids != "10" {
		t.Errorf("features = %v, want only 10", ids)
	}
	if len(objects(t, featureByID(t, b, "10"), "tickets")) != 1 {
		t.Error("Spec #10 lost its Ticket")
	}
}

func TestABoardWithNoSpecsCountsTheIssuesThatNeedTriage(t *testing.T) {
	t.Parallel()
	repo := githubRepo(t)
	fakeGh(t, []ghIssue{
		{Number: 1, Title: "A plain bug", State: "OPEN", Labels: []string{"needs-triage"}},
		{Number: 2, Title: "Idea: dark mode", State: "OPEN"},
	}, nil, true)
	f := startFh(t, t.TempDir())
	c := f.authorisedClient()
	f.addProject(c, repo)

	if note := f.board(c, repo)["note"]; note != "No Specs yet; 2 issues need triage" {
		t.Errorf("note = %q, want %q", note, "No Specs yet; 2 issues need triage")
	}
}

func TestUntriagedIsAnEmptyListWhenEveryIssueIsPlaced(t *testing.T) {
	t.Parallel()
	repo := githubRepo(t)
	fakeGh(t, loginIssues, nil, true)
	f := startFh(t, t.TempDir())
	c := f.authorisedClient()
	f.addProject(c, repo)

	if got := asJSON(f.board(c, repo)["untriaged"]); got != "[]" {
		t.Errorf("untriaged = %s, want []", got)
	}
}

func TestATicketWhoseParentIsAWayfinderIssueIsUntriagedWithANote(t *testing.T) {
	t.Parallel()
	repo := githubRepo(t)
	fakeGh(t, []ghIssue{
		{Number: 10, Title: "Spec: Login", State: "OPEN", Labels: []string{"ready-for-agent"}, SubIssues: []int{11}},
		{Number: 11, Title: "Form", State: "OPEN", Labels: []string{"ready-for-agent"}, Parent: 10},
		{Number: 30, Title: "Explore caching", State: "OPEN", Labels: []string{"wayfinder:map"}, SubIssues: []int{31}},
		{Number: 31, Title: "Measure hit rate", State: "OPEN", Labels: []string{"needs-triage"}, Parent: 30},
	}, nil, true)
	f := startFh(t, t.TempDir())
	c := f.authorisedClient()
	f.addProject(c, repo)

	b := f.board(c, repo)

	want := `[{"labels":["needs-triage"],"note":"parent #30 not on the board","number":"31","ref":"#31","title":"Measure hit rate","url":"https://github.com/someone/shop/issues/31"}]`
	if got := asJSON(b["untriaged"]); got != want {
		t.Errorf("untriaged = %s\nwant %s", got, want)
	}
	if len(objects(t, b, "features")) != 1 || len(objects(t, featureByID(t, b, "10"), "tickets")) != 1 {
		t.Errorf("features = %s, want only Spec #10 with its one Ticket", asJSON(b["features"]))
	}
}

func TestAReadyTicketWhoseParentIsOutsideTheIssueSetIsUntriagedWithANote(t *testing.T) {
	t.Parallel()
	repo := githubRepo(t)
	fakeGh(t, []ghIssue{
		{Number: 40, Title: "Retry uploads", State: "OPEN", Labels: []string{"ready-for-agent"}, Body: "Part of #7"},
	}, nil, true)
	f := startFh(t, t.TempDir())
	c := f.authorisedClient()
	f.addProject(c, repo)

	b := f.board(c, repo)

	want := `[{"labels":["ready-for-agent"],"note":"parent #7 not on the board","number":"40","ref":"#40","title":"Retry uploads","url":"https://github.com/someone/shop/issues/40"}]`
	if got := asJSON(b["untriaged"]); got != want {
		t.Errorf("untriaged = %s\nwant %s", got, want)
	}
	if got := asJSON(b["features"]); got != "[]" {
		t.Errorf("features = %s, want none", got)
	}
}

// #430: only a line that starts with "Part of #N" names a parent. The same
// words inside a sentence are prose about another issue.
func TestPartOfInsideASentenceDoesNotMakeAnIssueATicket(t *testing.T) {
	t.Parallel()
	repo := githubRepo(t)
	fakeGh(t, []ghIssue{
		{Number: 3, Title: "Old crash", State: "OPEN", Labels: []string{"bug"}},
		{Number: 24, Title: "Says why", State: "OPEN", Labels: []string{"spec", "ready-for-agent"},
			Body: "Grilled today. It also takes the first part of #3 (the permission half).\n\nNext-step rule (part of #3; later)."},
		// The written forms that do name a parent: a full stop or more text
		// after the number, a list item, bold.
		{Number: 30, Title: "Login", State: "OPEN", Labels: []string{"spec"}},
		{Number: 31, Title: "Form", State: "OPEN", Labels: []string{"ready-for-agent"}, Body: "Part of #30. See ADR 0015."},
		{Number: 32, Title: "Session", State: "OPEN", Labels: []string{"ready-for-agent"}, Body: "Intro.\n\n- part of #30"},
		{Number: 33, Title: "Logout", State: "OPEN", Labels: []string{"ready-for-agent"}, Body: "**Part of #30**"},
	}, nil, true)
	f := startFh(t, t.TempDir())
	c := f.authorisedClient()
	f.addProject(c, repo)

	b := f.board(c, repo)

	if got := len(objects(t, featureByID(t, b, "24"), "tickets")); got != 0 {
		t.Errorf("Spec #24 has %d Tickets, want it as a Feature of its own with none", got)
	}
	if got := len(objects(t, featureByID(t, b, "30"), "tickets")); got != 3 {
		t.Errorf("Spec #30 has %d Tickets, want #31, #32 and #33", got)
	}
	if got := len(objects(t, b, "features")); got != 2 {
		t.Errorf("features = %s, want #24 and #30 only: bug #3 is no Spec", asJSON(b["features"]))
	}
}

func TestAWayfinderChildOfAWayfinderIssueIsNowhereOnTheBoard(t *testing.T) {
	t.Parallel()
	repo := githubRepo(t)
	fakeGh(t, []ghIssue{
		{Number: 30, Title: "Explore caching", State: "OPEN", Labels: []string{"wayfinder:map"}, SubIssues: []int{31}},
		{Number: 31, Title: "Read the CDN docs", State: "OPEN", Labels: []string{"wayfinder:task"}, Parent: 30},
	}, nil, true)
	f := startFh(t, t.TempDir())
	c := f.authorisedClient()
	f.addProject(c, repo)

	b := f.board(c, repo)

	if got := asJSON(b["untriaged"]); got != "[]" {
		t.Errorf("untriaged = %s, want []", got)
	}
	if got := asJSON(b["features"]); got != "[]" {
		t.Errorf("features = %s, want none", got)
	}
}

// #66: a Spec closed while a Ticket is still open stays Shipped, and the
// board says which Tickets were left; a Spec closed after its Tickets says
// nothing.
func TestAClosedSpecWithAnOpenTicketSaysWhichTicketIsLeft(t *testing.T) {
	t.Parallel()
	repo := githubRepo(t)
	fakeGh(t, []ghIssue{
		{Number: 2, Title: "Closed early", State: "CLOSED", SubIssues: []int{3, 4}},
		{Number: 3, Title: "Left open", State: "OPEN", Labels: []string{"ready-for-agent"}, Parent: 2},
		{Number: 4, Title: "Done", State: "CLOSED", Labels: []string{"ready-for-agent"}, Parent: 2},
		{Number: 5, Title: "Closed on time", State: "CLOSED", SubIssues: []int{6}},
		{Number: 6, Title: "Done too", State: "CLOSED", Labels: []string{"ready-for-agent"}, Parent: 5},
	}, nil, true)
	f := startFh(t, t.TempDir())
	c := f.authorisedClient()
	f.addProject(c, repo)

	b := f.board(c, repo)

	early := featureByID(t, b, "2")
	if early["stage"] != "shipped" {
		t.Errorf("#2 stage = %v, want shipped (Spec closed)", early["stage"])
	}
	if note := early["note"]; note != "Spec closed with Ticket #3 open" {
		t.Errorf("#2 note = %v, want %q", note, "Spec closed with Ticket #3 open")
	}
	if s := ticketByNumber(t, early, "3")["stage"]; s != "tickets" {
		t.Errorf("#3 stage = %v, want tickets (its own Stage)", s)
	}
	if note, ok := featureByID(t, b, "5")["note"]; ok {
		t.Errorf("#5 note = %v, want none (every Ticket closed)", note)
	}
}

func TestAGhThatExitedCleanlyIsReadThoughAChildHoldsItsOutput(t *testing.T) {
	t.Parallel()
	repo := githubRepo(t)
	fakeGh(t, []ghIssue{{Number: 1, Title: "Spec", State: "OPEN", Labels: []string{"ready-for-agent"}}}, nil, true)
	// gh starts a child that keeps gh's stdout and stderr open after gh
	// answered and exited, as a credential helper or a pager might (#266).
	lingering := filepath.Join(t.TempDir(), "gh")
	writeFile(t, lingering, "#!/bin/sh\nsleep 4 &\nexec \""+filepath.Join(fakeGhDir(t), "bin", "gh")+"\" \"$@\"\n")
	if err := os.Chmod(lingering, 0o755); err != nil {
		t.Fatal(err)
	}
	git(t, repo, "config", "fhtest.gh", lingering)
	f := startFh(t, t.TempDir())
	c := f.authorisedClient()
	f.addProject(c, repo)

	b := f.board(c, repo)

	if got := featureByID(t, b, "1")["title"]; got != "Spec" {
		t.Errorf("feature #1 = %v, want Spec (note %v)", got, b["note"])
	}
}
