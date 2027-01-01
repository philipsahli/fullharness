package main_test

import (
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	bashguard "github.com/philipsahli/fullharness/scripts/bashguard"
)

// The Worktree the Agent works in; the commands run in it unless a case
// says otherwise.
const root = "/work/fh.worktrees/42-x"

func TestCheck(t *testing.T) {
	cases := []struct {
		command string
		block   bool
	}{
		// Reads, pipes to tail or grep, and the make and go calls AGENTS.md lists.
		{"cat AGENTS.md", false},
		{"sed -n 1,40p Makefile", false},
		{"sed -e 's/i/x/' file.txt", false},
		{"make check 2>&1 | tail -40", false},
		{"go test -race ./internal/app/ 2>&1 | grep -E 'FAIL|ok'", false},
		{"go build -o /dev/null ./cmd/fh", false},
		{"make check >/dev/null 2>&1", false},
		{"ls missing 2> /dev/null", false},
		{"echo oops >&2", false},
		{"gh pr create --title x --body-file .fh/scratch/pr.md", false},
		{"gh issue create --title x --body-file /work/fh.worktrees/42-x/.fh/scratch/i.md", false},
		{"grep -rn '->' internal | head", false},
		{"gh api repos/o/r/issues --jq '.[] | select(.number > 3)'", false},
		{`git log --format="%h > %s" -3`, false},
		{"git diff | tee /dev/stderr | wc -l", false},
		{"grep -i sed notes.txt", false},
		{"cmp <(sort a) <(sort b)", false},
		// A redirect inside the Worktree is not a Permission request.
		{"go test ./... > .fh/scratch/test.log 2>&1", false},
		{"echo x > /work/fh.worktrees/42-x/.fh/scratch/y", false},
		// A heredoc that is fed to a command and writes nothing.
		{"gh pr create --title x --body \"$(cat <<'EOF'\nfix a > b\nEOF\n)\"", false},
		{"go run ./scripts/x <<EOF\nline\nEOF", false},

		// sed -i in all its spellings.
		{"sed -i 's/a/b/' file.go", true},
		{"sed -i '' 's/a/b/' file.go", true},
		{"sed -i.bak 's/a/b/' file.go", true},
		{"sed -Ei 's/a/b/' file.go", true},
		{"sed --in-place 's/a/b/' file.go", true},
		{"/usr/bin/sed -i 's/a/b/' file.go", true},
		{"find . -name '*.go' | xargs sed -i 's/a/b/'", true},
		{"cd internal && sed -i 's/a/b/' x.go", true},
		// A redirect outside the Worktree.
		{"go test ./... > /tmp/test.log 2>&1", true},
		{"make check >> /tmp/check.log", true},
		{"echo x >~/notes.txt", true},
		{"echo x > ../other/file", true},
		{"go test ./... &> /tmp/all.log", true},
		{`echo x > "$HOME/x"`, true},
		// tee to a file.
		{"make check | tee check.log", true},
		{"make check 2>&1 | tee -a /tmp/check.log | tail", true},
		// A heredoc that writes a file, in or outside the Worktree.
		{"cat > internal/x.go <<'EOF'\npackage x\nEOF", true},
		{"cat <<EOF > .fh/scratch/body.md\nhello\nEOF", true},
		{"cat >> notes.md << EOF\nmore\nEOF", true},
		{"tee x.go <<EOF\npackage x\nEOF", true},
		// A heredoc and a redirect in different commands of one call: the
		// heredoc feeds a command, the redirect stays in the Worktree.
		{"go run ./x <<EOF\nl\nEOF\necho y > .fh/scratch/z", false},
		{"cat <<EOF | go run ./x\nline\nEOF\nmake check > .fh/scratch/out.log", false},
		// Other in-place editors, and sed run by find.
		{"find . -name '*.go' -exec sed -i 's/a/b/' {} +", true},
		{"find . -name '*.go' -execdir gsed -i 's/a/b/' {} \\;", true},
		{"gsed -i 's/a/b/' x.go", true},
		{"perl -i -pe 's/a/b/' x.go", true},
		{"perl -pi -e 's/a/b/' x.go", true},
		{"perl -pi.bak -e 's/a/b/' x.go", true},
		{"perl -ne 'print if /i/' x.go", false},
		{"find . -name '*.go' -exec grep -l x {} +", false},
		// >& with a file instead of a stream number.
		{"make check >& /tmp/check.log", true},
		{"make check >& .fh/scratch/check.log", false},
		// & runs a command in the background.
		{"go vet ./internal/a & go vet ./internal/b; wait", true},
		{"go test ./a 2>&1 | tail -20 & go test ./b 2>&1 | tail -60; wait", true},
		{"make check &", true},
		{"(make lint) & make test", true},
		// An & that is part of another operator, quoted or in a comment.
		{"go build ./... && go vet ./...", false},
		{"make check |& tail", false},
		{"make check &>> .fh/scratch/check.log", false},
		{"cat <&3", false},
		{"grep -n 'a & b' x.go", false},
		{"echo a \\& b", false},
		{"make lint # build & vet\nmake test", false},
		{"grep -c a#b x.go & wait", true},
		// Quotes inside "$(...)" don't end the outer string.
		{"git commit -m \"$(cat <<'EOF'\nRename \"Save & close\" button (don't)\nEOF\n)\"", false},
		{`echo "$(git log --format="%h & %s" -3)"`, false},
		{`echo "$(echo "$(echo "a & b")")" && make lint`, false},
		{`echo "$(echo "see #12")" > /tmp/x`, true},
		{`git commit -m "$(printf "%s" "fix (#755)")" > /tmp/x`, true},
		{`git commit -m "$(echo "fix #12")" && sed -i s/a/b/ x`, true},
		{`echo "$(echo "fix #12 now")" | tee /tmp/x`, true},
		{`echo "$(echo "a")" & wait`, true},
		{"git commit -m \"$(cat <<'EOF'\na \"b\" (c\nEOF\n)\" > /tmp/x", true},
		// A # that starts no comment, and a comment that ends at a backtick.
		{"echo $(date)#x > /tmp/x", true},
		{"echo `date`#x > /tmp/x", true},
		{"echo `echo a # c` > /tmp/x", true},
		{"ls *(#i)foo > /tmp/x", true},
		{"make lint # see `x` & y", false},
		// An & in arithmetic, an expansion, a case or $'...'.
		{"echo $((5 & 3))", false},
		{"(( x & 1 )) && echo odd", false},
		{"echo $((5 & 3)) > /tmp/x", true},
		{"echo ${x//&/and}", false},
		{"echo ${x//&/and} > /tmp/x", true},
		{"case a in a) echo 1 ;& b) echo 2 ;; esac", false},
		{"case a in a) echo 1 ;;& b) echo 2 ;; esac", false},
		{`echo $'it\'s a & b'`, false},
	}
	for _, c := range cases {
		reason := bashguard.Check(c.command, root, root)
		if got := reason != ""; got != c.block {
			t.Errorf("Check(%q) blocked = %v (reason %q), want %v", c.command, got, reason, c.block)
		}
	}
}

// A relative path counts from the directory the command runs in.
func TestCheckResolvesRelativePathsFromTheCommandsDirectory(t *testing.T) {
	if r := bashguard.Check("echo x > out.txt", "/tmp", root); r == "" {
		t.Errorf("a redirect from /tmp into /tmp was allowed")
	}
	if r := bashguard.Check("echo x > ../42-x/out.txt", root+"/internal/..", root); r != "" {
		t.Errorf("a redirect back into the Worktree was blocked: %s", r)
	}
}

func hookInput(command, cwd string) *strings.Reader {
	in, _ := json.Marshal(map[string]any{ // a map of strings always marshals
		"cwd":        cwd,
		"tool_input": map[string]string{"command": command},
	})
	return strings.NewReader(string(in))
}

// Run's exit codes are Claude Code's contract: 2 blocks the call, anything
// else but 0 is a hook error and lets it run.
func TestRunExitsTwoOnlyForABlock(t *testing.T) {
	dir := t.TempDir()
	var stderr strings.Builder
	if code := bashguard.Run(hookInput("sed -i s/a/b/ x", dir), &stderr, bashguard.Check); code != 2 {
		t.Fatalf("a block exited %d, want 2", code)
	}
	for _, want := range []string{"Edit or Write tool", ".fh/scratch/"} {
		if !strings.Contains(stderr.String(), want) {
			t.Errorf("block message %q lacks %q", stderr.String(), want)
		}
	}
	stderr.Reset()
	if code := bashguard.Run(hookInput("make lint & make test", dir), &stderr, bashguard.Check); code != 2 {
		t.Fatalf("a background command exited %d, want 2", code)
	}
	if !strings.Contains(stderr.String(), "its own Bash call") || strings.Contains(stderr.String(), "writes a file") {
		t.Errorf("block message %q, want it to say how to run commands side by side", stderr.String())
	}
	if code := bashguard.Run(hookInput("make check 2>&1 | tail", dir), io.Discard, bashguard.Check); code != 0 {
		t.Errorf("an allowed call exited %d, want 0", code)
	}
	if code := bashguard.Run(strings.NewReader("not json"), io.Discard, bashguard.Check); code != 1 {
		t.Errorf("bad input exited %d, want 1", code)
	}
}

// A bug in the guard must not block every call: Go exits 2 on a panic.
func TestRunTurnsAPanicIntoAHookError(t *testing.T) {
	panics := func(string, string, string) string { panic("a bug") }
	var stderr strings.Builder
	if code := bashguard.Run(hookInput("ls", t.TempDir()), &stderr, panics); code != 1 {
		t.Fatalf("a panic exited %d, want 1", code)
	}
	if !strings.Contains(stderr.String(), "a bug") {
		t.Errorf("stderr %q doesn't name the panic", stderr.String())
	}
}

// The Worktree is the git top level of the directory the command runs in, so
// a Session that started in the main checkout and works in a Worktree may
// write inside that Worktree.
func TestRootIsTheGitTopLevelOfTheCommandsDirectory(t *testing.T) {
	repo, err := filepath.EvalSymlinks(t.TempDir()) // macOS: /var is /private/var
	if err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command("git", "init", "-q", repo).CombinedOutput(); err != nil {
		t.Fatalf("git init: %v: %s", err, out)
	}
	sub := filepath.Join(repo, "internal")
	if err := os.Mkdir(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("CLAUDE_PROJECT_DIR", "/somewhere/else")
	if got := bashguard.Root(sub); got != repo {
		t.Errorf("Root(%s) = %s, want %s", sub, got, repo)
	}

	outside := t.TempDir()
	if got := bashguard.Root(outside); got != "/somewhere/else" {
		t.Errorf("outside git, Root = %s, want CLAUDE_PROJECT_DIR", got)
	}
	t.Setenv("CLAUDE_PROJECT_DIR", "")
	if got := bashguard.Root(outside); got != outside {
		t.Errorf("outside git without CLAUDE_PROJECT_DIR, Root = %s, want %s", got, outside)
	}
}
