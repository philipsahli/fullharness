// Command bashguard is a Claude Code PreToolUse hook for the Bash tool
// (.claude/settings.json). It refuses a shell command that writes a file the
// way AGENTS.md forbids: sed -i, a redirect to a path outside the Worktree,
// tee to a file, or a heredoc that writes a file. Such a call waits for a
// Permission request, which can take hours: on 2026-12-10 three sed -i calls
// held the Session for #282 about 4 hours, and #683's Agent wrote files with
// python3 and a heredoc.
//
// It reads the hook's JSON on stdin and exits 2 with the reason on stderr,
// which Claude Code shows the Agent in place of running the call. Any other
// failure exits 1, which Claude Code treats as a hook error and runs the
// call anyway: a broken guard must not stop every Session. The hook builds
// it into .fh/bin and runs that, because go run reports any non-zero exit as
// 1, which would turn every block into a hook error.
//
// The shell parsing is a sketch, not a shell: it tracks quotes, heredoc
// bodies and the operators that end a command, enough for the commands
// Agents write. A write it can't see (a python3 script, a variable in front
// of the path) passes, and the Permission request still catches it.
package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

func main() {
	var in struct {
		Cwd       string `json:"cwd"`
		ToolInput struct {
			Command string `json:"command"`
		} `json:"tool_input"`
	}
	if err := json.NewDecoder(os.Stdin).Decode(&in); err != nil {
		fmt.Fprintln(os.Stderr, "bashguard:", err)
		os.Exit(1)
	}
	cwd := in.Cwd
	if cwd == "" {
		cwd, _ = os.Getwd() // "" only makes relative paths look outside
	}
	// The directory the Session started in: the Worktree for an fh Session.
	root := os.Getenv("CLAUDE_PROJECT_DIR")
	if root == "" {
		root = cwd
	}
	if reason := Check(in.ToolInput.Command, cwd, root); reason != "" {
		fmt.Fprintf(os.Stderr, "Blocked: %s. A shell call that writes a file waits for a Permission request (AGENTS.md, Allow list). "+
			"Change a file with the Edit or Write tool; write a scratch file with the Write tool under .fh/scratch/ in the Worktree; "+
			"shorten long output with a pipe to tail or grep.\n", reason)
		os.Exit(2)
	}
}

// Check returns why command must not run, or "" when it may. cwd is the
// directory it runs in and root the Worktree; both are absolute.
func Check(command, cwd, root string) string {
	p := parse(command)
	for _, words := range p.commands {
		i := commandIndex(words)
		if i < 0 {
			continue
		}
		switch filepath.Base(words[i]) {
		case "sed":
			for _, w := range words[i+1:] {
				if w == "--in-place" || strings.HasPrefix(w, "--in-place=") ||
					(strings.HasPrefix(w, "-") && !strings.HasPrefix(w, "--") && strings.Contains(w, "i")) {
					return "sed -i edits a file in place"
				}
			}
		case "tee":
			for _, w := range words[i+1:] {
				if !strings.HasPrefix(w, "-") && !isDevice(w) {
					return "tee writes to the file " + w
				}
			}
		}
	}
	toFile := false
	for _, t := range p.targets {
		if isDevice(t) {
			continue
		}
		toFile = true
		if outside(t, cwd, root) {
			return "the redirect to " + t + " writes outside the Worktree"
		}
	}
	if p.heredoc && toFile {
		return "a heredoc redirected to a file writes that file"
	}
	return ""
}

// wrappers run the command that follows them.
var wrappers = map[string]bool{
	"env": true, "sudo": true, "command": true, "exec": true, "nohup": true,
	"time": true, "xargs": true, "nice": true, "builtin": true,
}

// commandIndex returns the index of the word that names the command run,
// after variable assignments and wrappers such as xargs, or -1.
func commandIndex(words []string) int {
	wrapped := false
	for i, w := range words {
		switch {
		case isAssignment(w):
		case wrappers[filepath.Base(w)]:
			wrapped = true
		case wrapped && strings.HasPrefix(w, "-"):
		default:
			return i
		}
	}
	return -1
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
	for _, home := range []string{"~", "$HOME", "${HOME}", "$TMPDIR", "${TMPDIR}"} {
		if strings.HasPrefix(target, home) {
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

type parsed struct {
	commands [][]string // the words of each simple command, quotes removed
	targets  []string   // the file of each output redirect
	heredoc  bool
}

// parse splits command into simple commands and output redirects. Text in
// quotes and heredoc bodies is never read as an operator.
func parse(command string) parsed {
	var p parsed
	var words []string
	var heredocs []string // delimiters whose bodies start at the next newline
	end := func() {
		if len(words) > 0 {
			p.commands = append(p.commands, words)
		}
		words = nil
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
			for _, delim := range heredocs {
				i = skipBody(s, i, delim)
			}
			heredocs = nil
		case c == '&' && i+1 < len(s) && s[i+1] == '>':
			i++ // &> and &>> send both streams to the file
		case strings.IndexByte("|;&()`", c) >= 0:
			end()
			i++
		case c == '<':
			switch {
			case strings.HasPrefix(s[i:], "<<<"):
				i += 3
			case strings.HasPrefix(s[i:], "<<"):
				i += 2
				dash := i < len(s) && s[i] == '-'
				if dash {
					i++
				}
				i = skipBlanks(s, i)
				var delim string
				delim, i = readWord(s, i)
				if dash {
					delim = "\t" + delim // marks a body whose lines may start with tabs
				}
				heredocs = append(heredocs, delim)
				p.heredoc = true
			case strings.HasPrefix(s[i:], "<("):
				end()
				i += 2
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
				_, i = readWord(s, i+1) // 2>&1, >&2: a copy of a stream, no file
			case i < len(s) && s[i] == '(':
				end() // >(cmd): a process, no file
				i++
			default:
				var target string
				target, i = readWord(s, skipBlanks(s, i))
				if target != "" {
					p.targets = append(p.targets, target)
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
			words = append(words, w)
		}
	}
	end()
	return p
}

// readWord reads one shell word from s[i:] and returns it without its quotes,
// with the index after it.
func readWord(s string, i int) (string, int) {
	var b strings.Builder
	for i < len(s) {
		c := s[i]
		switch {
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
	return b.String(), i
}

func skipBlanks(s string, i int) int {
	for i < len(s) && (s[i] == ' ' || s[i] == '\t') {
		i++
	}
	return i
}

// skipBody returns the index after a heredoc body that starts at s[i:] and
// ends with a line equal to delim; a delim that starts with a tab came from
// <<- and allows leading tabs.
func skipBody(s string, i int, delim string) int {
	tabs := strings.HasPrefix(delim, "\t")
	delim = strings.TrimPrefix(delim, "\t")
	for i < len(s) {
		line, rest, found := strings.Cut(s[i:], "\n")
		next := len(s)
		if found {
			next = len(s) - len(rest)
		}
		if tabs {
			line = strings.TrimLeft(line, "\t")
		}
		i = next
		if line == delim {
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
