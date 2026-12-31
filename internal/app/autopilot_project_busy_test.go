package app_test

import (
	"net/http"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/coder/websocket"
)

// Project busy with #N (#562): a Feature in Now that waits only because
// another Feature's Autopilot turn runs says so. The status reads whose
// turn takes the turn slot from the same decision the runner makes before
// it starts a turn, so the two never disagree: while the status says
// "busy with login", the runner starts nothing for search, and once the
// runner lets search start, search is no longer busy.

// waitIdleReason reads events from tab until an "autopilot" event gives
// Feature id an idle status with idle reason reason, and returns it.
func waitIdleReason(t *testing.T, tab *websocket.Conn, id, reason string) map[string]any {
	t.Helper()
	deadline := time.Now().Add(waitBudget)
	for time.Now().Before(deadline) {
		ev := nextEvent(t, tab, time.Until(deadline))
		if ev == nil {
			break
		}
		if ev["type"] != "autopilot" {
			continue
		}
		if s := statusIn(t, ev, "statuses", id); s != nil && s["kind"] == "idle" && s["reason"] == reason {
			return s
		}
	}
	t.Fatalf("Feature %s never became idle with reason %s", id, reason)
	return nil
}

// busyWith is the Features an idle Autopilot status is busy with: those
// its idle reason "project-busy" names.
func busyWith(st map[string]any) []any {
	why, _ := st["why"].(map[string]any)
	if st["kind"] != "idle" || why["reason"] != "project-busy" {
		return nil
	}
	features, _ := why["features"].([]any)
	return features
}

// snapshotStatus is Feature id's Autopilot status in a new tab's snapshot.
func snapshotStatus(t *testing.T, f *fh, c *http.Client, id string) map[string]any {
	t.Helper()
	tab, _, err := f.dialWS(c, f.origin())
	if err != nil {
		t.Fatal(err)
	}
	return statusIn(t, readEvent(t, tab), "autopilot", id)
}

// The gate is a path relative to the Agent's folder, the Session's
// Worktree, so each Ticket's turn holds until the test opens that
// Worktree's gate.
const worktreeGate = "fh-test-gate"

func openWorktreeGate(t *testing.T, session map[string]any) {
	t.Helper()
	wt, _ := session["worktree"].(string)
	if wt == "" {
		t.Fatalf("Session %v has no Worktree", session["id"])
	}
	writeFile(t, filepath.Join(wt, worktreeGate), "")
}

func TestTheStatusAndTheRunnerAgreeWhoHoldsTheProject(t *testing.T) {
	t.Parallel()
	for _, verdict := range []string{"asking", "done"} {
		t.Run(verdict, func(t *testing.T) {
			f := startAutopilotFh(t, script{"default": []any{map[string]any{"waitFile": worktreeGate}, map[string]any{"say": "Opened a PR."}}}, verdict)
			c := f.authorisedClient()
			repo := realPath(t, newRepo(t, t.TempDir(), "shop"))
			scratch(t, repo, "login/spec.md", nowSpec("Login"))
			scratch(t, repo, "login/issues/01-form.md", ticket("01", "Login form", "ready-for-agent", "None"))
			scratch(t, repo, "search/spec.md", nowSpec("Search"))
			scratch(t, repo, "search/issues/01-box.md", ticket("01", "Search box", "ready-for-agent", "None"))
			f.addProject(c, repo)
			tab := f.connectTab(c)
			f.setAutopilotTurns(c, repo, 1)

			// Login's turn runs and takes the Project's one turn: Search,
			// Startable too, is busy with Login, and the runner starts
			// nothing for it.
			login := f.waitAutopilotSessions(c, 1)[0]
			if link, _ := login["link"].(map[string]any); link["feature"] != "login" {
				t.Fatalf("Autopilot started %v first, want login", link)
			}
			if got := busyWith(waitIdleReason(t, tab, "search", "project-busy")); !slices.Equal(got, []any{"login"}) {
				t.Errorf("search busy with %v, want [login]", got)
			}
			time.Sleep(300 * time.Millisecond) //nolint:forbidigo // #533: Autopilot looks every 50 ms
			if n := len(f.autopilotSessions(c)); n != 1 {
				t.Fatalf("%d Autopilot Sessions while the status says busy with login, want 1", n)
			}
			openWorktreeGate(t, login)

			// The end of the turn frees the turn slot, whatever its verdict:
			// Search's turn runs, and Search is busy no more.
			waitStatus(t, tab, "search", "running")
			st := snapshotStatus(t, f, c, "login")
			if verdict == "asking" {
				// Login waits for the user at a Stop point, which holds only
				// Login (#351).
				if st["kind"] != "waiting" || st["reason"] != "asking" {
					t.Errorf("login %v, want waiting at its question", st)
				}
			} else if got := busyWith(st); !slices.Equal(got, []any{"search"}) {
				// Login, with nothing left to start, is now busy with Search.
				t.Errorf("login busy with %v, want [search]", got)
			}
			for _, s := range f.autopilotSessions(c) {
				if s["id"] != login["id"] {
					openWorktreeGate(t, s)
				}
			}
		})
	}
}
