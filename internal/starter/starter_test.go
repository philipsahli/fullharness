package starter_test

import (
	"errors"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/philipsahli/fullharness/internal/agent"
	"github.com/philipsahli/fullharness/internal/project"
	"github.com/philipsahli/fullharness/internal/session"
	"github.com/philipsahli/fullharness/internal/starter"
	"github.com/philipsahli/fullharness/internal/state"
)

// Both requests are refused before any Agent runs, so the Agent's command
// is a path that doesn't exist: a Starter that wrongly starts it fails.
// The route's answer for each, 400, is tested over HTTP in internal/app
// (TestNoSessionInAnAgentWorktree, TestStartRefusesAnUnknownAgent).
func TestStarterRefusesAnUnknownAgentAndAnAgentWorktree(t *testing.T) {
	s, repo, agentWT := newStarter(t)

	for name, tc := range map[string]struct {
		req starter.Request
		why starter.Why
	}{
		"unknown Agent":  {starter.Request{Project: repo, Worktree: repo, Agent: "nope"}, starter.NoAgent},
		"Agent worktree": {starter.Request{Project: repo, Worktree: agentWT, Agent: "fake"}, starter.AgentWorktree},
	} {
		_, err := s.Start(tc.req)
		var refused *starter.RefusedError
		if !errors.As(err, &refused) || refused.Why != tc.why {
			t.Errorf("%s: err = %#v, want a *starter.RefusedError with Why %d", name, err, tc.why)
		}
	}
	if sums := s.Sessions.List(); len(sums) != 0 {
		t.Errorf("Sessions = %v, want none", sums)
	}
}

// newStarter returns a Starter for one Project, repo, which has an Agent
// worktree at agentWT: a git worktree fh didn't create.
func newStarter(t *testing.T) (s *starter.Starter, repo, agentWT string) {
	// Isolate git from the developer's config (signing, hooks).
	for k, v := range map[string]string{
		"GIT_CONFIG_GLOBAL": os.DevNull, "GIT_CONFIG_NOSYSTEM": "1",
		"GIT_AUTHOR_NAME": "fh test", "GIT_AUTHOR_EMAIL": "fh-test@example.com",
		"GIT_COMMITTER_NAME": "fh test", "GIT_COMMITTER_EMAIL": "fh-test@example.com",
	} {
		t.Setenv(k, v)
	}
	parent, err := filepath.EvalSymlinks(t.TempDir()) // git reports /private/var on macOS
	if err != nil {
		t.Fatal(err)
	}
	repo, agentWT = filepath.Join(parent, "shop"), filepath.Join(parent, "agent-made")
	if err := os.Mkdir(repo, 0o755); err != nil {
		t.Fatal(err)
	}
	git(t, repo, "init", "-q", "-b", "main")
	git(t, repo, "commit", "-q", "--allow-empty", "-m", "first")
	git(t, repo, "worktree", "add", "-q", "-b", "agent-made", agentWT)

	dir := t.TempDir()
	st, err := state.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	reg, err := project.Open(dir, st.CreatedWorktree, func(string) (bool, error) { return false, nil }, func([]project.Project) {})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(reg.Close)
	if _, err := reg.Add(repo); err != nil {
		t.Fatal(err)
	}
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	sessions := session.New(session.Config{LogDir: t.TempDir(), Broadcast: func(any) {}, Log: log, StartTimeout: 10 * time.Second})
	return &starter.Starter{
		Projects: reg, Sessions: sessions, State: st, Log: log,
		Agents: []agent.Definition{{ID: "fake", Name: "Fake", Command: []string{filepath.Join(parent, "no-such-agent")}}},
		Specs:  func(string) ([]string, bool) { return nil, false },
	}, repo, agentWT
}

func git(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}
