package tracker

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

// The writes fh runs itself (ADR 0008), one function each. Every write
// takes the Project's repo and a Ref as the board serves it ("#42" on
// GitHub, ".scratch/<feature>/…md" in local markdown), so a caller needs no
// knowledge of which tracker the Project has.

// ErrBadRef: the ref names no Spec or Ticket fh may write in this Project.
var ErrBadRef = errors.New("not a Spec or Ticket of this Project")

// ErrNoWrites: the Project's tracker is one fh can't write (none or
// unsupported).
var ErrNoWrites = errors.New("fh can't write to this Project's Issue tracker")

// MarkReady labels the Spec or Ticket ref ready-for-agent. On GitHub it
// adds the label and removes needs-triage and needs-info; in local
// markdown it sets the file's Status line. A gh failure comes back with
// gh's own message.
func MarkReady(ctx context.Context, repo, ref string) error {
	switch kind, _ := Detect(repo); kind {
	case KindGitHub:
		n, ok := issueNumber(ref)
		if !ok {
			return fmt.Errorf("%w: %q", ErrBadRef, ref)
		}
		_, err := gh(ctx, repo, "issue", "edit", n, "--add-label", ReadyLabel,
			"--remove-label", "needs-triage", "--remove-label", "needs-info")
		return err
	case KindLocal:
		path, ok := localItem(repo, ref)
		if !ok {
			return fmt.Errorf("%w: %q", ErrBadRef, ref)
		}
		return setLine(path, "Status", ReadyLabel)
	default:
		return ErrNoWrites
	}
}

// CommentPR posts body as a comment on PR n, such as Looks good at
// Screenshot review (ADR-0014). PRs are GitHub's only, so this runs gh in
// the repo; a gh failure comes back with gh's own message.
func CommentPR(ctx context.Context, repo string, n int, body string) error {
	if kind, _ := Detect(repo); kind != KindGitHub {
		return ErrNoWrites
	}
	_, err := gh(ctx, repo, "pr", "comment", strconv.Itoa(n), "--body", body)
	return err
}

// ErrBadGroup: the group is not a Roadmap group fh knows.
var ErrBadGroup = errors.New("not a Roadmap group: send now, next or later")

// roadmapGroups are the Roadmap groups (ADR 0005), with the colour of
// their label: the Autopilot status colours of running, idle and off.
var roadmapGroups = map[string]string{RoadmapNow: "6a2fd6", RoadmapNext: "0b6e85", "later": "5f6b7a"}

// SetRoadmap moves the Spec ref to the Roadmap group to (ADR 0005). On
// GitHub it adds roadmap:<to> and removes roadmap:<from>, the group the
// board last read for it (empty for none); a label the repo lacks is
// created the first time and the edit run again. In local markdown it
// sets the spec.md's Roadmap line, and from isn't needed. A gh failure
// comes back with gh's own message.
func SetRoadmap(ctx context.Context, repo, ref, from, to string) error {
	if _, ok := roadmapGroups[to]; !ok {
		return fmt.Errorf("%w: %q", ErrBadGroup, to)
	}
	switch kind, _ := Detect(repo); kind {
	case KindGitHub:
		n, ok := issueNumber(ref)
		if !ok {
			return fmt.Errorf("%w: %q", ErrBadRef, ref)
		}
		label := "roadmap:" + to
		args := []string{"issue", "edit", n, "--add-label", label}
		if from != "" && from != to {
			args = append(args, "--remove-label", "roadmap:"+from)
		}
		_, err := gh(ctx, repo, args...)
		// gh names a label the repo lacks "'<name>' not found".
		if err != nil && strings.Contains(err.Error(), "'"+label+"' not found") {
			// --force: another fh, or a person, may have made it meanwhile.
			if _, cerr := gh(ctx, repo, "label", "create", label, "--color", roadmapGroups[to],
				"--description", "Roadmap group, set by fullharness (ADR 0005)", "--force"); cerr != nil {
				return cerr
			}
			_, err = gh(ctx, repo, args...)
		}
		return err
	case KindLocal:
		path, ok := localItem(repo, ref)
		if !ok || filepath.Base(path) != "spec.md" {
			return fmt.Errorf("%w: %q", ErrBadRef, ref)
		}
		return setLine(path, "Roadmap", to)
	default:
		return ErrNoWrites
	}
}

// ErrEmptyNote: a review note must say something.
var ErrEmptyNote = errors.New("write a note")

// reviewNotes is the heading local markdown keeps review notes under.
const reviewNotes = "## Review notes"

// CommentSpec adds the user's review note to the Spec ref (ADR 0014,
// Reject). On GitHub it is a comment on the Spec issue. Local markdown has
// no comments, so the note goes into spec.md itself, quoted under a
// "## Review notes" heading at the end, which the revision turn reads with
// the Spec. A gh failure comes back with gh's own message.
func CommentSpec(ctx context.Context, repo, ref, note string) error {
	note = strings.TrimSpace(note)
	if note == "" {
		return ErrEmptyNote
	}
	switch kind, _ := Detect(repo); kind {
	case KindGitHub:
		n, ok := issueNumber(ref)
		if !ok {
			return fmt.Errorf("%w: %q", ErrBadRef, ref)
		}
		_, err := gh(ctx, repo, "issue", "comment", n, "--body", "Rejected at Approve spec in fullharness:\n\n"+note)
		return err
	case KindLocal:
		path, ok := localItem(repo, ref)
		if !ok || filepath.Base(path) != "spec.md" {
			return fmt.Errorf("%w: %q", ErrBadRef, ref)
		}
		return appendReviewNote(path, note)
	default:
		return ErrNoWrites
	}
}

// aiMark opens every comment fh posts for an Agent's triage (#704): the
// line the triage skill puts on what it writes, so a reader of the issue
// knows no person wrote it.
const aiMark = "> *This was generated by AI during triage.*"

// WriteTriage writes an accepted Triage proposal to the GitHub issue ref
// (#704), in this order: it adds labels (it removes none), makes the issue
// a sub-issue of parent ("#N"; empty for none), replacing a parent it had,
// and posts comment under aiMark. A gh failure stops it there and comes
// back with gh's own message. It reads the issue first and skips the
// labels it has and a parent it has already, so a retry after a failed
// comment writes only the comment: GitHub may refuse a second sub-issue
// write of the same parent. The comment comes last, so it is never posted
// twice. A label the repo lacks fails the write; fh doesn't make labels an
// Agent proposed. GitHub only: a triage turn picks numbered issues.
func WriteTriage(ctx context.Context, repo, ref string, labels []string, parent, comment string) error {
	n, err := githubIssue(repo, ref)
	if err != nil {
		return err
	}
	p, ok := "", true
	if parent != "" {
		p, ok = issueNumber(parent)
	}
	if !ok {
		return fmt.Errorf("%w: %q", ErrBadRef, parent)
	}
	num, _ := strconv.Atoi(n) // issueNumber matched digits
	issue, found, err := FetchNumbered(ctx, repo, num)
	switch {
	case err != nil:
		return err
	case !found:
		return fmt.Errorf("%w: %q", ErrBadRef, ref)
	}
	if err := addLabels(ctx, repo, n, issue, labels); err != nil {
		return err
	}
	// GitHub's REST call names the child by its id, not its number.
	if p != "" && !strings.HasSuffix(issue.ParentURL, "/issues/"+p) {
		if _, err := gh(ctx, repo, "api", "--method", "POST", "repos/{owner}/{repo}/issues/"+p+"/sub_issues",
			"-F", "sub_issue_id="+strconv.FormatInt(issue.ID, 10), "-F", "replace_parent=true"); err != nil {
			return err
		}
	}
	return commentTriage(ctx, repo, n, comment)
}

// addLabels adds to issue n those of labels it lacks.
func addLabels(ctx context.Context, repo, n string, issue Numbered, labels []string) error {
	args := []string{"issue", "edit", n}
	for _, l := range labels {
		if !slices.ContainsFunc(issue.Labels, func(has Label) bool { return has.Name == l }) {
			args = append(args, "--add-label", l)
		}
	}
	if len(args) == 3 {
		return nil
	}
	_, err := gh(ctx, repo, args...)
	return err
}

// commentTriage posts body on issue n under aiMark, which it adds unless
// body starts with it already; an empty body posts nothing.
func commentTriage(ctx context.Context, repo, n, body string) error {
	body = strings.TrimSpace(body)
	if body == "" {
		return nil
	}
	if !strings.HasPrefix(body, aiMark) {
		body = aiMark + "\n\n" + body
	}
	_, err := gh(ctx, repo, "issue", "comment", n, "--body", body)
	return err
}

// githubIssue is the number of the issue ref in repo's GitHub tracker:
// ErrNoWrites for any other tracker, ErrBadRef for a ref that isn't one.
func githubIssue(repo, ref string) (string, error) {
	if kind, _ := Detect(repo); kind != KindGitHub {
		return "", ErrNoWrites
	}
	n, ok := issueNumber(ref)
	if !ok {
		return "", fmt.Errorf("%w: %q", ErrBadRef, ref)
	}
	return n, nil
}

// appendReviewNote adds note to the end of the spec.md at path, quoted, as
// one more entry under the Review notes heading; the first note adds the
// heading. Every other byte stays.
func appendReviewNote(path, note string) error {
	b, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	text := strings.TrimRight(string(b), "\n")
	if !slices.Contains(strings.Split(text, "\n"), reviewNotes) {
		text += "\n\n" + reviewNotes
	}
	quoted := "> " + strings.ReplaceAll(note, "\n", "\n> ")
	text += "\n\nRejected at Approve spec on " + time.Now().Format("2006-01-02") + ":\n\n" + quoted + "\n"
	return replaceFile(path, []byte(text))
}

var issueRef = regexp.MustCompile(`^#?([1-9]\d*)$`)

func issueNumber(ref string) (string, bool) {
	m := issueRef.FindStringSubmatch(ref)
	if m == nil {
		return "", false
	}
	return m[1], true
}

// localRef is a Spec or Ticket file as ReadLocal names it.
var localRef = regexp.MustCompile(`^\.scratch/([^/]+)/(spec\.md|issues/[^/]+\.md)$`)

// localItem is the file ref names under repo, if ref is a Spec or Ticket
// file that exists: a ref can't leave .scratch, and a link isn't followed.
func localItem(repo, ref string) (string, bool) {
	m := localRef.FindStringSubmatch(ref)
	// The pattern keeps every part to one path segment; only the feature
	// folder could still be "." or "..".
	if m == nil || m[1] == "." || m[1] == ".." {
		return "", false
	}
	path := filepath.Join(repo, filepath.FromSlash(ref))
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() {
		return "", false
	}
	// A linked folder on the way could still lead out of .scratch.
	resolved, err := filepath.EvalSymlinks(path)
	if err != nil {
		return "", false
	}
	root, err := filepath.EvalSymlinks(filepath.Join(repo, ".scratch"))
	if err != nil || !strings.HasPrefix(resolved, root+string(filepath.Separator)) {
		return "", false
	}
	return path, true
}

// setLine rewrites the file's first name line, such as Status or Roadmap
// (the one ReadLocal reads), to value, keeping its bold or plain form and
// every other byte. A file without one gets a bold line after its heading.
// The file is replaced in one rename, so a reader never sees half of it.
func setLine(path, name, value string) error {
	b, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	lines := strings.Split(string(b), "\n")
	done := false
	for i, line := range lines {
		text := strings.TrimLeft(line, " \t")
		indent := line[:len(line)-len(text)]
		end := "" // a CRLF file keeps its \r
		if strings.HasSuffix(text, "\r") {
			end = "\r"
		}
		for _, prefix := range []string{"**" + name + ":**", name + ":"} {
			if strings.HasPrefix(text, prefix) {
				lines[i] = indent + prefix + " " + value + end
				done = true
				break
			}
		}
		if done {
			break
		}
	}
	if !done {
		at := 0 // no heading: the line goes first
		for i, line := range lines {
			if strings.HasPrefix(strings.TrimSpace(line), "# ") {
				at = i + 1
				break
			}
		}
		add := []string{"**" + name + ":** " + value, ""}
		if at > 0 {
			add = []string{"", "**" + name + ":** " + value}
		}
		lines = append(lines[:at], append(add, lines[at:]...)...)
	}
	return replaceFile(path, []byte(strings.Join(lines, "\n")))
}

// replaceFile writes data to a temporary file beside path, with path's
// mode, and renames it over path.
func replaceFile(path string, data []byte) error {
	info, err := os.Stat(path)
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+".fh-*")
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(tmp.Name()) }() // gone after the rename; on failure, the leftover
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close() // the write error is the one to report
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Chmod(tmp.Name(), info.Mode().Perm()); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}

// Merge methods, in the order fh takes them (ADR-0016).
const (
	MergeSquash = "squash"
	MergeCommit = "merge"
	MergeRebase = "rebase"
)

// ErrNoMergeMethod: the repo allows none of the merge methods.
var ErrNoMergeMethod = errors.New("the repository allows no merge method")

// MergeMethods are the merge methods GitHub allows in repo, in the order
// fh takes them: squash, then a merge commit, then rebase. fh merges with
// the first.
func MergeMethods(ctx context.Context, repo string) ([]string, error) {
	out, err := gh(ctx, repo, "repo", "view", "--json", "squashMergeAllowed,mergeCommitAllowed,rebaseMergeAllowed")
	if err != nil {
		return nil, err
	}
	var v struct {
		Squash bool `json:"squashMergeAllowed"`
		Merge  bool `json:"mergeCommitAllowed"`
		Rebase bool `json:"rebaseMergeAllowed"`
	}
	if err := json.Unmarshal(out, &v); err != nil {
		return nil, fmt.Errorf("reading gh's repository: %w", err)
	}
	allowed := []string{}
	for _, m := range []struct {
		ok   bool
		name string
	}{{v.Squash, MergeSquash}, {v.Merge, MergeCommit}, {v.Rebase, MergeRebase}} {
		if m.ok {
			allowed = append(allowed, m.name)
		}
	}
	if len(allowed) == 0 {
		return nil, ErrNoMergeMethod
	}
	return allowed, nil
}

// MergePR merges PR n with method, only if its head is still head: a push
// since fh read the PR makes gh refuse. It never deletes the branch, which
// a Worktree may have checked out, and never sets auto-merge (ADR-0016). A
// gh failure comes back with gh's own message.
func MergePR(ctx context.Context, repo string, n int, method, head string) error {
	if !HasGitHubRemote(repo) {
		return ErrNoWrites
	}
	_, err := gh(ctx, repo, "pr", "merge", strconv.Itoa(n), "--"+method, "--match-head-commit", head)
	return err
}

// ClosedStatus is the Status line fh gives a local markdown Ticket or Spec
// it closes; ReadLocal reads it as closed.
const ClosedStatus = "closed"

// CloseTicket closes the Ticket ref after PR pr was merged without closing
// it (the Merge dialog's Also close box, ADR-0016). On GitHub it closes the
// issue as completed with a comment naming the PR; in local markdown it
// sets the file's Status line. A gh failure comes back with gh's own
// message.
func CloseTicket(ctx context.Context, repo, ref string, pr int) error {
	switch kind, _ := Detect(repo); kind {
	case KindGitHub:
		n, ok := issueNumber(ref)
		if !ok {
			return fmt.Errorf("%w: %q", ErrBadRef, ref)
		}
		_, err := gh(ctx, repo, "issue", "close", n, "--reason", "completed",
			"--comment", "Merged in PR #"+strconv.Itoa(pr)+".")
		return err
	case KindLocal:
		path, ok := localItem(repo, ref)
		if !ok || filepath.Base(path) == "spec.md" {
			return fmt.Errorf("%w: %q", ErrBadRef, ref)
		}
		return setLine(path, "Status", ClosedStatus)
	default:
		return ErrNoWrites
	}
}

// SpecCloseComment is the comment fh closes a Spec with: the merged PRs of
// its Tickets, ascending, each once. It is empty when prs is, and then the
// Spec is closed without a comment.
func SpecCloseComment(prs []int) string {
	prs = slices.Compact(slices.Sorted(slices.Values(prs)))
	if len(prs) == 0 {
		return ""
	}
	names := make([]string, len(prs))
	for i, n := range prs {
		names[i] = "PR #" + strconv.Itoa(n)
	}
	return "Shipped in " + strings.Join(names, ", ") + "."
}

// CloseSpec closes the Spec ref once all its Tickets are closed (ADR 0008,
// ADR-0016); prs are the merged PRs of its Tickets. On GitHub it closes the
// issue as completed with SpecCloseComment; in local markdown, which has no
// comments, it sets spec.md's Status line. The caller checks the Tickets.
// A gh failure comes back with gh's own message.
func CloseSpec(ctx context.Context, repo, ref string, prs []int) error {
	switch kind, _ := Detect(repo); kind {
	case KindGitHub:
		n, ok := issueNumber(ref)
		if !ok {
			return fmt.Errorf("%w: %q", ErrBadRef, ref)
		}
		args := []string{"issue", "close", n, "--reason", "completed"}
		if c := SpecCloseComment(prs); c != "" {
			args = append(args, "--comment", c)
		}
		_, err := gh(ctx, repo, args...)
		return err
	case KindLocal:
		path, ok := localItem(repo, ref)
		if !ok || filepath.Base(path) != "spec.md" {
			return fmt.Errorf("%w: %q", ErrBadRef, ref)
		}
		return setLine(path, "Status", ClosedStatus)
	default:
		return ErrNoWrites
	}
}

// ErrNoLocalReopen: ADR 0008 lists no reopen for a local markdown Spec.
var ErrNoLocalReopen = errors.New("fh reopens a Spec only on GitHub: edit the Status line of spec.md")

// ReopenSpec reopens the Spec ref, which was closed while a Ticket is still
// open (ADR 0008). GitHub only. A gh failure comes back with gh's own
// message.
func ReopenSpec(ctx context.Context, repo, ref string) error {
	switch kind, _ := Detect(repo); kind {
	case KindGitHub:
		n, ok := issueNumber(ref)
		if !ok {
			return fmt.Errorf("%w: %q", ErrBadRef, ref)
		}
		_, err := gh(ctx, repo, "issue", "reopen", n)
		return err
	case KindLocal:
		return ErrNoLocalReopen
	default:
		return ErrNoWrites
	}
}
