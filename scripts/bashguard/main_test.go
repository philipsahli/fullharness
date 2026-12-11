package main_test

import (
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
