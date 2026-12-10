package app_test

import (
	"fmt"
	"net/http"
	"path/filepath"
	"slices"
	"testing"

	"github.com/coder/websocket"
)

// vcsMoved is a line Claude Code's adapter writes to stderr, which fh keeps
// in the Session log, when the Agent's git state changes (#653). The adapter
// prints the SDK message it doesn't handle; fh reads its cwd.
func vcsMoved(cwd string) map[string]any {
	return map[string]any{"stderr": fmt.Sprintf(`Unexpected case: {"type":"system","subtype":"vcs_state_changed","kind":"push","cwd":%q,"session_id":"x"}`, cwd)}
}

// movedFh starts fh with a Project, an Agent worktree at moved that fh
// didn't create, and a Session in a Worktree fh created. prompts are the
// fake Agent's prompts; the Session has had its first turn.
func movedFh(t *testing.T, prompts func(repo, moved string) map[string]any) (f *fh, tab *websocket.Conn, repo, moved, own, id string) {
	t.Helper()
	parent := realPath(t, t.TempDir())
	repo = newRepo(t, parent, "shop")
	moved = filepath.Join(parent, "shop.worktrees", "295-moved")
	git(t, repo, "worktree", "add", "-q", "-b", "295-moved", moved)
	f = startFhWithAgent(t, script{"prompts": prompts(repo, moved)})
	c := f.authorisedClient()
	f.addProject(c, repo)
	tab = f.connectTab(c)
	id = f.startSession(c, map[string]any{"project": repo, "branch": "298-own", "agent": "claude"})
	own, _ = waitState(t, tab, id, "idle")["worktree"].(string)
	return f, tab, repo, moved, own, id
}

func TestASessionThatMovesIntoAnotherWorktreeOfTheProjectAdoptsIt(t *testing.T) {
	t.Parallel()
	f, tab, _, moved, own, id := movedFh(t, func(_, moved string) map[string]any {
		// The second event is from a folder inside the Worktree.
		return map[string]any{"move": []any{vcsMoved(moved), vcsMoved(filepath.Join(moved, "web"))}}
	})
	c := f.authorisedClient()
	rail := f.connectTab(c)
	if status, body := f.prompt(c, id, "move"); status != http.StatusAccepted {
		t.Fatalf("prompt: status %d (%v)", status, body)
	}

	waitFor(t, tab, id, "adopted", func(s map[string]any) bool { return s["worktree"] == moved })
	// The moved-to Worktree is fh's now; the old one stays fh's, with no
	// Session, so it can be removed.
	waitProjects(t, rail, "both Worktrees fh's, the old one free", func(ps []map[string]any) bool {
		var gotMoved, gotOwn map[string]any
		for _, w := range worktrees(t, ps[0]) {
			switch w["path"] {
			case moved:
				gotMoved = w
			case own:
				gotOwn = w
			}
		}
		return gotMoved != nil && gotMoved["agent"] == false &&
			gotOwn != nil && gotOwn["agent"] == false && gotOwn["removal"] == ""
	})
}

func TestASessionAdoptsNoWorktreeForOneEventOrForAFolderOutsideTheProjectsWorktrees(t *testing.T) {
	t.Parallel()
	outside := realPath(t, t.TempDir())
	var visit string
	f, tab, _, moved, own, id := movedFh(t, func(repo, moved string) map[string]any {
		visit = filepath.Join(filepath.Dir(moved), "visit")
		git(t, repo, "worktree", "add", "-q", "-b", "visit", visit)
		sub := filepath.Join(repo, ".claude", "worktrees", "agent-a3f19c")
		git(t, repo, "worktree", "add", "-q", "-b", "agent-a3f19c", sub)
		return map[string]any{
			"sub":     []any{vcsMoved(sub), vcsMoved(sub)},         // a subagent's Worktree, which Claude Code deletes
			"once":    []any{vcsMoved(visit)},                      // one event, as from a Claude subagent's Worktree
			"outside": []any{vcsMoved(outside), vcsMoved(outside)}, // not a Worktree of the Project
			"main":    []any{vcsMoved(repo), vcsMoved(repo)},       // the main tree is never a Session's
			"move":    []any{vcsMoved(moved), vcsMoved(moved)},
		}
	})
	c := f.authorisedClient()
	// seen lists each Worktree the Session's events named, in order.
	seen := []string{own}
	note := func(s map[string]any) {
		if w, _ := s["worktree"].(string); w != seen[len(seen)-1] {
			seen = append(seen, w)
		}
	}
	for _, p := range []string{"once", "sub", "outside", "main"} {
		if status, body := f.prompt(c, id, p); status != http.StatusAccepted {
			t.Fatalf("prompt %s: status %d (%v)", p, status, body)
		}
		waitFor(t, tab, id, p+" ended", func(s map[string]any) bool {
			note(s)
			return s["state"] == "waiting" && s["waiting"] == "turn"
		})
	}
	if status, body := f.prompt(c, id, "move"); status != http.StatusAccepted {
		t.Fatalf("prompt move: status %d (%v)", status, body)
	}
	// fh reads stderr lines in order, so once the last turn's move is
	// adopted, every earlier event has been read.
	waitFor(t, tab, id, "adopted", func(s map[string]any) bool {
		note(s)
		return s["worktree"] == moved
	})
	if want := []string{own, moved}; !slices.Equal(seen, want) {
		t.Errorf("the Session's Worktree went %v, want %v", seen, want)
	}
}
