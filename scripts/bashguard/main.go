// Command bashguard is a Claude Code PreToolUse hook for the Bash tool
// (.claude/settings.json). It refuses a shell command that writes a file the
// way AGENTS.md forbids: sed -i or perl -i, a redirect to a path outside the
// Worktree, tee to a file, or a heredoc redirected to a file. It also refuses
// a command run in the background with &, which no allow rule covers. Such a
// call waits for a Permission request, which can take hours: on 2026-12-10
// three sed -i calls held the Session for #282 about 4 hours, #683's Agent
// wrote files with python3 and a heredoc, and on 2026-12-31 two go test runs
// joined with & held the Session for #668 for 25 hours.
//
// It reads the hook's JSON on stdin and exits 2 with the reason on stderr,
// which Claude Code shows the Agent in place of running the call. Any other
// failure, a panic included, exits 1, which Claude Code treats as a hook
// error and runs the call anyway: a broken guard must not stop every
// Session. The hook builds it into .fh/bin and runs that, because go run
// reports any non-zero exit as 1, which would turn every block into a hook
// error.
//
// The shell parsing is a sketch, not a shell: it tracks quotes, heredoc
// bodies and the operators that end a command, enough for the commands
// Agents write. A write it can't see (a python3 script, a variable in front
// of the path) passes, and the Permission request still catches it. Syntax it
// misreads can also make it refuse a call that has no such write or &.
package main

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

func main() {
	os.Exit(Run(os.Stdin, os.Stderr, Check))
}

// Run reads one hook input from stdin, asks check about its command and
// returns the exit code: 2 to block, 0 to allow, 1 when the guard itself
// failed.
func Run(stdin io.Reader, stderr io.Writer, check func(command, cwd, root string) string) (code int) {
	defer func() {
		// Go exits 2 on a panic, which Claude Code reads as a block.
		if r := recover(); r != nil {
			_, _ = fmt.Fprintln(stderr, "bashguard: panic:", r) // the exit code is what counts
			code = 1
		}
	}()
	var in struct {
		Cwd       string `json:"cwd"`
		ToolInput struct {
			Command string `json:"command"`
		} `json:"tool_input"`
	}
	if err := json.NewDecoder(stdin).Decode(&in); err != nil {
		_, _ = fmt.Fprintln(stderr, "bashguard:", err) // the exit code is what counts
		return 1
	}
	cwd := in.Cwd
	if cwd == "" {
		cwd, _ = os.Getwd() // "" only makes relative paths look outside
	}
	reason := check(in.ToolInput.Command, cwd, Root(cwd))
	if reason == "" {
		return 0
	}
	advice := writeAdvice
	if reason == inBackground {
		advice = backgroundAdvice
	}
	// The exit code blocks the call even when the message can't be written.
	_, _ = fmt.Fprintf(stderr, "Blocked: %s. %s\n", reason, advice)
	return 2
}

// inBackground is Check's reason for a command that ends in &.
const inBackground = "& runs a command in the background"

const (
	writeAdvice = "A shell call that writes a file waits for a Permission request (AGENTS.md, Allow list). " +
		"Change a file with the Edit or Write tool; write a scratch file with the Write tool under .fh/scratch/ in the Worktree; " +
		"shorten long output with a pipe to tail or grep."
	backgroundAdvice = "A call with & waits for a Permission request, even when each command is on the Allow list (AGENTS.md). " +
		"Send each command as its own Bash call, several in one message to run them side by side."
)

// Root returns the Worktree a command in cwd works in: the git top level of
// cwd. CLAUDE_PROJECT_DIR, where the Session started, is not enough: a
// Session that starts in the main checkout and works in a Worktree would see
// every write there as outside. Outside git it falls back to
// CLAUDE_PROJECT_DIR, then to cwd.
func Root(cwd string) string {
	out, err := exec.Command("git", "-C", cwd, "rev-parse", "--show-toplevel").Output()
	if top := strings.TrimSpace(string(out)); err == nil && top != "" {
		return top
	}
	if dir := os.Getenv("CLAUDE_PROJECT_DIR"); dir != "" {
		return dir
	}
	return cwd
}

// Check returns why command must not run, or "" when it may. cwd is the
// directory it runs in and root the Worktree; both are absolute.
func Check(command, cwd, root string) string {
	for _, c := range parse(command) {
		if c.background {
			return inBackground
		}
		for _, i := range commandStarts(c.words) {
			if reason := checkCommand(c.words[i:]); reason != "" {
				return reason
			}
		}
		toFile := false
		for _, t := range c.targets {
			if isDevice(t) {
				continue
			}
			toFile = true
			if outside(t, cwd, root) {
				return "the redirect to " + t + " writes outside the Worktree"
			}
		}
		if c.heredoc && toFile {
			return "a heredoc redirected to a file writes that file"
		}
	}
	return ""
}

// checkCommand checks the command named by words[0] and its arguments.
func checkCommand(words []string) string {
	switch filepath.Base(words[0]) {
	case "sed", "gsed", "perl":
		for _, w := range words[1:] {
			if w == "--in-place" || strings.HasPrefix(w, "--in-place=") ||
				(strings.HasPrefix(w, "-") && !strings.HasPrefix(w, "--") && strings.Contains(w, "i")) {
				return filepath.Base(words[0]) + " -i edits a file in place"
			}
		}
	case "tee":
		for _, w := range words[1:] {
			if !strings.HasPrefix(w, "-") && !isDevice(w) {
				return "tee writes to the file " + w
			}
		}
	}
	return ""
}

// wrappers run the command that follows them.
var wrappers = map[string]bool{
	"env": true, "sudo": true, "command": true, "exec": true, "nohup": true,
	"time": true, "xargs": true, "nice": true, "builtin": true,
}

// commandStarts returns the indexes of the words that name a command run:
// the first after variable assignments and wrappers such as xargs, and each
// one after find's -exec.
func commandStarts(words []string) []int {
	var starts []int
	wrapped := false
	for i, w := range words {
		switch {
		case isAssignment(w):
			continue
		case wrappers[filepath.Base(w)]:
			wrapped = true
			continue
		case wrapped && strings.HasPrefix(w, "-"):
			continue
		}
		starts = append(starts, i)
		break
	}
	for i, w := range words[:max(len(words)-1, 0)] {
		switch w {
		case "-exec", "-execdir", "-ok", "-okdir":
			starts = append(starts, i+1)
		}
	}
	return starts
}

func isAssignment(w string) bool {
	name, _, ok := strings.Cut(w, "=")
	if !ok || name == "" {
		return false
	}
	for i, r := range name {
		if r != '_' && (r < 'A' || r > 'Z') && (r < 'a' || r > 'z') && (i == 0 || r < '0' || r > '9') {
			return false
		}
	}
	return true
}

func isDevice(path string) bool {
	switch path {
	case "/dev/null", "/dev/stdout", "/dev/stderr", "/dev/tty":
		return true
	}
	return strings.HasPrefix(path, "/dev/fd/")
}

// outside reports whether a redirect target lies outside root. A target that
// starts with another variable can't be resolved and counts as inside.
func outside(target, cwd, root string) bool {
	for _, prefix := range []string{"~", "$HOME", "${HOME}", "$TMPDIR", "${TMPDIR}"} {
		if strings.HasPrefix(target, prefix) {
			return true
		}
	}
	if strings.HasPrefix(target, "$") {
		return false
	}
	if !filepath.IsAbs(target) {
		target = filepath.Join(cwd, target)
	}
	rel, err := filepath.Rel(filepath.Clean(root), filepath.Clean(target))
	return err != nil || rel == ".." || strings.HasPrefix(rel, "../")
}

// simple is one simple command: its words with quotes removed, the file of
// each output redirect, whether it reads a heredoc, and whether & ends it.
type simple struct {
	words      []string
	targets    []string
	heredoc    bool
	background bool
}

// heredoc is a body that starts at the next newline and ends with a line
// equal to delim; tabs is set for <<-, whose lines may start with tabs.
type heredoc struct {
	delim string
	tabs  bool
}

// parse splits command into simple commands. Text in quotes, comments and
// heredoc bodies is never read as an operator.
func parse(command string) []simple {
	var cmds []simple
	var cur simple
	var pending []heredoc
	inBackticks := false
	end := func() {
		if len(cur.words) > 0 || len(cur.targets) > 0 || cur.heredoc || cur.background {
			cmds = append(cmds, cur)
		}
		cur = simple{}
	}
	s := command
	i := 0
	for i < len(s) {
		c := s[i]
		switch {
		case c == ' ' || c == '\t':
			i++
		case c == '\n':
			end()
			i++
			for _, h := range pending {
				i = skipBody(s, i, h)
			}
			pending = nil
		case c == '&' && i+1 < len(s) && s[i+1] == '>':
			i++ // &> and &>> send both streams to the file
		case strings.HasPrefix(s[i:], "&&") || strings.HasPrefix(s[i:], "|&"):
			end()
			i += 2
		case c == '&':
			cur.background = true
			end()
			i++
		case startsComment(s, i):
			for i < len(s) && s[i] != '\n' && (s[i] != '`' || !inBackticks) {
				i++
			}
		case strings.HasPrefix(s[i:], ";;&"):
			end()
			i += 3
		case strings.HasPrefix(s[i:], ";&"): // ;& and ;;& end a branch of a case
			end()
			i += 2
		case strings.HasPrefix(s[i:], "(("):
			i = skipParens(s, i+1) // arithmetic: no commands, and & is an operator on numbers
		case strings.IndexByte("|;()`", c) >= 0:
			inBackticks = inBackticks != (c == '`')
			end()
			i++
		case c == '<':
			switch {
			case strings.HasPrefix(s[i:], "<<<"):
				i += 3
			case strings.HasPrefix(s[i:], "<<"):
				i += 2
				h := heredoc{tabs: i < len(s) && s[i] == '-'}
				if h.tabs {
					i++
				}
				h.delim, i = readWord(s, skipBlanks(s, i))
				pending = append(pending, h)
				cur.heredoc = true
			case strings.HasPrefix(s[i:], "<("):
				end()
				i += 2
			case strings.HasPrefix(s[i:], "<&"): // <&3 copies a stream
				_, i = readWord(s, skipBlanks(s, i+2))
			default:
				i++
				_, i = readWord(s, skipBlanks(s, i))
			}
		case c == '>':
			i++
			if i < len(s) && (s[i] == '>' || s[i] == '|') {
				i++
			}
			switch {
			case i < len(s) && s[i] == '&':
				// 2>&1 and >&2 copy a stream; >& file writes both to a file.
				var w string
				w, i = readWord(s, skipBlanks(s, i+1))
				if w != "" && w != "-" && !isNumber(w) {
					cur.targets = append(cur.targets, w)
				}
			case i < len(s) && s[i] == '(':
				end() // >(cmd): a process, no file
				i++
			default:
				var target string
				target, i = readWord(s, skipBlanks(s, i))
				if target != "" {
					cur.targets = append(cur.targets, target)
				}
			}
		default:
			var w string
			w, i = readWord(s, i)
			if i < len(s) && (s[i] == '>' || s[i] == '<') && isNumber(w) {
				continue // the 2 of 2>: a stream number, not a word
			}
			if w == "$" && i < len(s) && s[i] == '(' {
				continue // $( starts a command, which '(' handles
			}
			cur.words = append(cur.words, w)
		}
	}
	end()
	return cmds
}

// readWord reads one shell word from s[i:] and returns it without its quotes,
// with the index after it.
func readWord(s string, i int) (string, int) {
	var b strings.Builder
	for i < len(s) {
		c := s[i]
		switch {
		case strings.HasPrefix(s[i:], "$'"): // unlike '...', it has escapes
			for i += 2; i < len(s) && s[i] != '\''; i++ {
				if s[i] == '\\' && i+1 < len(s) {
					i++
				}
				b.WriteByte(s[i])
			}
			i++
		case strings.HasPrefix(s[i:], "${") && strings.IndexByte(s[i:], '}') > 0:
			j := i + strings.IndexByte(s[i:], '}') + 1
			b.WriteString(s[i:j])
			i = j
		case strings.IndexByte(" \t\n|;&<>()`", c) >= 0:
			return b.String(), i
		case c == '\'':
			j := strings.IndexByte(s[i+1:], '\'')
			if j < 0 {
				b.WriteString(s[i+1:])
				return b.String(), len(s)
			}
			b.WriteString(s[i+1 : i+1+j])
			i += j + 2
		case c == '"':
			i++
			for i < len(s) && s[i] != '"' {
				if strings.HasPrefix(s[i:], "$(") {
					// The quotes in $(...) are its own and don't end this string.
					j := skipSubstitution(s, i+2)
					b.WriteString(s[i:j])
					i = j
					continue
				}
				if s[i] == '\\' && i+1 < len(s) {
					i++
				}
				b.WriteByte(s[i])
				i++
			}
			i++
		case c == '\\' && i+1 < len(s):
			b.WriteByte(s[i+1])
			i += 2
		default:
			b.WriteByte(c)
			i++
		}
	}
	return b.String(), min(i, len(s)) // an unclosed quote steps past the end
}

// startsComment reports whether the # at s[i] starts a comment: only at the
// start of a word, so not in a#b or $(date)#x.
func startsComment(s string, i int) bool {
	return s[i] == '#' && (i == 0 || strings.IndexByte(" \t\n;&|", s[i-1]) >= 0)
}

// skipSubstitution returns the index after the ) that ends the $( whose
// content starts at s[i:]. It reads quotes, comments and heredoc bodies, so a
// ) in them doesn't count.
func skipSubstitution(s string, i int) int {
	if strings.HasPrefix(s[i:], "(") {
		return skipParens(s, i) // $((...)): a << in it is no heredoc
	}
	var pending []heredoc
	for depth := 1; i < len(s); {
		switch {
		case s[i] == '(':
			depth++
			i++
		case s[i] == ')':
			depth--
			i++
			if depth == 0 {
				return i
			}
		case s[i] == '\n':
			i++
			for _, h := range pending {
				i = skipBody(s, i, h)
			}
			pending = nil
		case startsComment(s, i):
			for i < len(s) && s[i] != '\n' {
				i++
			}
		case strings.HasPrefix(s[i:], "<<<"):
			i += 3
		case strings.HasPrefix(s[i:], "<<"):
			i += 2
			h := heredoc{tabs: i < len(s) && s[i] == '-'}
			if h.tabs {
				i++
			}
			h.delim, i = readWord(s, skipBlanks(s, i))
			pending = append(pending, h)
		case strings.IndexByte(" \t|;&<>`", s[i]) >= 0:
			i++
		default:
			_, i = readWord(s, i)
		}
	}
	return i
}

// skipParens returns the index after the ) that closes the ( before s[i:].
func skipParens(s string, i int) int {
	for depth := 1; i < len(s); i++ {
		switch s[i] {
		case '(':
			depth++
		case ')':
			depth--
			if depth == 0 {
				return i + 1
			}
		}
	}
	return i
}

func skipBlanks(s string, i int) int {
	for i < len(s) && (s[i] == ' ' || s[i] == '\t') {
		i++
	}
	return i
}

// skipBody returns the index after the body of h that starts at s[i:].
func skipBody(s string, i int, h heredoc) int {
	for i < len(s) {
		line, rest, found := strings.Cut(s[i:], "\n")
		next := len(s)
		if found {
			next = len(s) - len(rest)
		}
		if h.tabs {
			line = strings.TrimLeft(line, "\t")
		}
		i = next
		if line == h.delim {
			break
		}
	}
	return i
}

func isNumber(w string) bool {
	if w == "" {
		return false
	}
	for _, r := range w {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}
