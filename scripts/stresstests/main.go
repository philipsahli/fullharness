// Command stresstests prints what make stress runs: the Go tests that were
// added or changed against origin/main, committed or not. One line per
// package: its path and a -run pattern, for example
//
//	./internal/session ^(TestCancel|TestQueue)$
//
// It prints nothing when no test changed. A change to code that is not a
// test selects nothing: the nightly job stresses every test (#522,
// .github/workflows/stress.yml). STRESS_BASE changes the base.
package main

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

func main() {
	base := os.Getenv("STRESS_BASE")
	if base == "" {
		base = "origin/main"
	}
	lines, err := run(base)
	if err != nil {
		fmt.Fprintln(os.Stderr, "stresstests:", err)
		os.Exit(1)
	}
	for _, l := range lines {
		fmt.Println(l)
	}
}

func run(base string) ([]string, error) {
	// The fork point, so that work merged to main since the branch started
	// doesn't count as this branch's change.
	fork, err := git("merge-base", base, "HEAD")
	if err != nil {
		return nil, err
	}
	fork = strings.TrimSpace(fork)
	tracked, err := git("diff", "--name-only", fork)
	if err != nil {
		return nil, err
	}
	untracked, err := git("ls-files", "--others", "--exclude-standard")
	if err != nil {
		return nil, err
	}

	byPkg := map[string][]string{}
	for _, file := range strings.Fields(tracked + "\n" + untracked) {
		if !strings.HasSuffix(file, "_test.go") {
			continue
		}
		src, err := os.ReadFile(file)
		if err != nil {
			continue // deleted on this branch
		}
		var changed []Span
		whole := false
		if _, err := git("cat-file", "-e", fork+":"+file); err != nil {
			whole = true // a new file: every line is new
		} else {
			diff, err := git("diff", "-U0", fork, "--", file)
			if err != nil {
				return nil, err
			}
			changed = Hunks(diff)
		}
		tests, err := SelectTests(file, src, changed, whole)
		if err != nil {
			return nil, err
		}
		if len(tests) > 0 {
			pkg := "./" + filepath.ToSlash(filepath.Dir(file))
			byPkg[pkg] = append(byPkg[pkg], tests...)
		}
	}

	var out []string
	for pkg, tests := range byPkg {
		sort.Strings(tests)
		out = append(out, pkg+" ^("+strings.Join(tests, "|")+")$")
	}
	sort.Strings(out)
	return out, nil
}

func git(args ...string) (string, error) {
	out, err := exec.Command("git", args...).Output()
	if err != nil {
		return "", fmt.Errorf("git %s: %w", strings.Join(args, " "), err)
	}
	return string(out), nil
}

// Span is a range of lines in the file as it is now, both ends included.
type Span struct{ From, To int }

var hunkHeader = regexp.MustCompile(`(?m)^@@ -\d+(?:,\d+)? \+(\d+)(?:,(\d+))? @@`)

// Hunks reads the changed line ranges of the new file out of a `git diff
// -U0`. A hunk that only removes lines has no line of its own in the new
// file; it counts as a change to the line it was removed after, which is
// inside the same function unless the whole function went.
func Hunks(diff string) []Span {
	var out []Span
	for _, m := range hunkHeader.FindAllStringSubmatch(diff, -1) {
		from, _ := strconv.Atoi(m[1])
		n := 1
		if m[2] != "" {
			n, _ = strconv.Atoi(m[2])
		}
		if n == 0 {
			out = append(out, Span{from, from})
			continue
		}
		out = append(out, Span{from, from + n - 1})
	}
	return out
}

// SelectTests names the Test functions of one test file that the changed
// lines touch. A changed line outside every Test function (a helper,
// TestMain, a fixture, an import) may change what any test of the file does,
// so it selects all of them; so does whole, for a new file.
func SelectTests(name string, src []byte, changed []Span, whole bool) ([]string, error) {
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, name, src, parser.ParseComments)
	if err != nil {
		return nil, err
	}
	type fn struct {
		name string
		Span
	}
	var tests []fn
	for _, d := range f.Decls {
		fd, ok := d.(*ast.FuncDecl)
		if !ok || fd.Recv != nil || !isTest(fd.Name.Name) {
			continue
		}
		start := fd.Pos()
		if fd.Doc != nil {
			start = fd.Doc.Pos()
		}
		tests = append(tests, fn{fd.Name.Name, Span{fset.Position(start).Line, fset.Position(fd.End()).Line}})
	}

	picked := map[string]bool{}
	for _, c := range changed {
		inside := false
		for _, t := range tests {
			if c.From <= t.To && c.To >= t.From {
				picked[t.name] = true
				// A change can start in one test and end past it.
				inside = inside || (c.From >= t.From && c.To <= t.To)
			}
		}
		if !inside {
			whole = true
		}
	}
	var out []string
	for _, t := range tests {
		if whole || picked[t.name] {
			out = append(out, t.name)
		}
	}
	return out, nil
}

// isTest reports whether go test runs a function of this name as a test:
// "Test" followed by nothing or by something that is not a lower-case
// letter. TestMain is the package's setup, not a test.
func isTest(name string) bool {
	rest, ok := strings.CutPrefix(name, "Test")
	if !ok || name == "TestMain" {
		return false
	}
	return rest == "" || rest[0] < 'a' || rest[0] > 'z'
}
