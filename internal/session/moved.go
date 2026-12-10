package session

import (
	"bytes"
	"encoding/json"
	"io"
	"os"
)

// movesToAdopt is how many vcs_state_changed events in a row must come from
// the same other Worktree before the Session adopts it (#653). Real Session
// logs show single events from Worktrees the Agent only passed through:
// Claude Code subagents' .claude/worktrees/agent-*, and one push from an
// unrelated Worktree. The real move had 4 in a row.
const movesToAdopt = 2

// vcsCwd is the cwd of a vcs_state_changed line, or "" for any other line.
// Claude Code's adapter writes the SDK's vcs_state_changed message to stderr
// as `Unexpected case: {...}` because it has no ACP update for it; this is
// fh's only report of where the Agent's git commands run.
func vcsCwd(line []byte) string {
	if !bytes.Contains(line, []byte(`"vcs_state_changed"`)) {
		return ""
	}
	i := bytes.IndexByte(line, '{')
	if i < 0 {
		return ""
	}
	var m struct {
		Subtype string `json:"subtype"`
		Cwd     string `json:"cwd"`
	}
	if json.Unmarshal(line[i:], &m) != nil || m.Subtype != "vcs_state_changed" {
		return ""
	}
	return m.Cwd
}

// cwdWriter passes the Agent's stderr through to the Session log and calls
// cwd for each vcs_state_changed line. exec.Cmd copies stderr in one
// goroutine, so Write is never called concurrently.
type cwdWriter struct {
	w       io.Writer
	cwd     func(string)
	partial []byte // a line not yet ended by '\n'
}

// Write always takes all of p: a failed log write must not end the copy,
// or the Agent's next stderr write would fail on the closed pipe.
func (c *cwdWriter) Write(p []byte) (int, error) {
	_, _ = c.w.Write(p) // a lost log line is the only loss, as when the Agent wrote to the log itself
	c.partial = append(c.partial, p...)
	for {
		i := bytes.IndexByte(c.partial, '\n')
		if i < 0 {
			break
		}
		if cwd := vcsCwd(c.partial[:i]); cwd != "" {
			c.cwd(cwd)
		}
		c.partial = c.partial[i+1:]
	}
	// A line this long is no event fh reads; don't hold it.
	if len(c.partial) > 64<<10 {
		c.partial = nil
	}
	return len(p), nil
}

// moves counts vcs_state_changed events in a row from one other Worktree.
// One Agent process has one; it is used only by that process's stderr
// goroutine.
type moves struct {
	worktree string
	n        int
}

// seen notes an event from cwd, and reports the Worktree to adopt once
// movesToAdopt events in a row came from it. resolve maps cwd to a
// Worktree of the Project, "" when there is none; current is the
// Session's Worktree now.
func (m *moves) seen(cwd, current string, resolve func(string) string) string {
	wt := resolve(cwd)
	if wt == "" || wt == current {
		m.worktree, m.n = "", 0
		return ""
	}
	if wt != m.worktree {
		m.worktree, m.n = wt, 0
	}
	m.n++
	if m.n < movesToAdopt {
		return ""
	}
	m.worktree, m.n = "", 0
	return wt
}

// agentStderr returns the file the Agent writes its stderr to, and a func
// to call once acp.Start returned; that func's channel closes once all of
// the Agent's stderr is in the Session log. Without Config.Worktree it is the
// Session log itself. With it, it is a pipe that a goroutine copies to the
// log, reading vcs_state_changed lines on the way. The pipe is fh's own,
// not one exec.Cmd makes for a non-file Writer: exec.Cmd's Wait would wait
// for that copy, so a process outside the Agent's process group that kept
// stderr open would stop the Session from ever ending.
func (s *session) agentStderr(logFile *os.File) (*os.File, func() <-chan struct{}) {
	direct := func() <-chan struct{} {
		done := make(chan struct{})
		close(done)
		return done
	}
	if s.m.cfg.Worktree == nil {
		return logFile, direct
	}
	// A second handle: run closes logFile when it returns, and the copy
	// goes on for as long as the Agent runs.
	logCopy, err := os.OpenFile(s.logPath, os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		s.m.cfg.Log.Warn("session log: no second handle; moves to another Worktree go unnoticed", "session", s.sum.ID, "err", err)
		return logFile, direct
	}
	r, w, err := os.Pipe()
	if err != nil {
		_ = logCopy.Close()
		s.m.cfg.Log.Warn("stderr pipe failed; moves to another Worktree go unnoticed", "session", s.sum.ID, "err", err)
		return logFile, direct
	}
	return w, func() <-chan struct{} {
		_ = w.Close() // the Agent has its own copy; EOF comes when it exits
		done := make(chan struct{})
		// The events are read in a goroutine of their own: resolving one
		// runs git, and the copy must keep draining the pipe meanwhile, or
		// the Agent blocks on a full stderr. Events are a few per git push;
		// one that finds the queue full is dropped.
		cwds := make(chan string, 16)
		go func() {
			var mv moves
			for cwd := range cwds {
				sum := s.summary()
				if wt := mv.seen(cwd, sum.Worktree, func(cwd string) string { return s.m.cfg.Worktree(sum.Project, cwd) }); wt != "" {
					s.m.adopt(s, wt)
				}
			}
		}()
		go func() {
			defer close(done)
			defer close(cwds)
			defer func() { _ = r.Close(); _ = logCopy.Close() }()
			_, _ = io.Copy(&cwdWriter{w: logCopy, cwd: func(cwd string) {
				select {
				case cwds <- cwd:
				default:
				}
			}}, r)
		}()
		return done
	}
}
