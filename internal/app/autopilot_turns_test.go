package app_test

import (
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The Project setting for how many Autopilot turns run at once (#352, ADR
// 0020): 1 to 4, and 2 until the user changes it.

// turnsOf is the setting of the one Project, as GET /api/state shows it.
func (f *fh) turnsOf(c *http.Client) any {
	f.t.Helper()
	return objects(f.t, f.state(c), "projects")[0]["autopilotTurns"]
}

// A Project saved before the setting existed, or with a 0, reads 2.
func TestAProjectSavedWithoutAutopilotTurnsReads2(t *testing.T) {
	t.Parallel()
	for name, line := range map[string]string{"no key": "", "0": "autopilotTurns = 0\n"} {
		t.Run(name, func(t *testing.T) {
			repo := realPath(t, newRepo(t, t.TempDir(), "shop"))
			dir := t.TempDir()
			opts := autopilotOptions(t, dir, script{}, verdicts(t, "done"))
			writeFile(t, filepath.Join(dir, "projects.toml"), fmt.Sprintf("[[project]]\npath = %q\nautopilot = true\n%s", repo, line))
			f := startFhWith(t, opts)
			if got := f.turnsOf(f.authorisedClient()); got != 2.0 {
				t.Errorf("autopilotTurns %v, want 2", got)
			}
		})
	}
}

func TestTheAutopilotTurnsAre1To4AndSurviveARestart(t *testing.T) {
	t.Parallel()
	f := startAutopilotFh(t, script{}, "done")
	c := f.authorisedClient()
	repo := realPath(t, newRepo(t, t.TempDir(), "shop"))
	f.addProject(c, repo)
	if got := f.turnsOf(c); got != 2.0 {
		t.Errorf("a new Project has %v turns at once, want 2", got)
	}

	f.setAutopilotTurns(c, repo, 3)
	for _, n := range []int{0, 5, -1} {
		status, body := f.post(c, "/api/projects/autopilot", map[string]any{"path": repo, "on": true, "autopilotTurns": n})
		if status != http.StatusBadRequest || !strings.Contains(fmt.Sprint(body), "1 to 4") {
			t.Errorf("%d turns: status %d (%v), want 400 that says 1 to 4", n, status, body)
		}
	}
	// The switch alone, as the Loop view sends it, keeps the turns.
	f.setAutopilot(c, repo, false)
	f.setAutopilot(c, repo, true)
	if got := f.turnsOf(c); got != 3.0 {
		t.Errorf("autopilotTurns %v, want the 3 set before", got)
	}

	f.stop()
	saved, err := os.ReadFile(filepath.Join(f.opts.Dir, "projects.toml"))
	if err != nil || !strings.Contains(string(saved), "autopilotTurns = 3") {
		t.Errorf("projects.toml %q (%v), want autopilotTurns = 3", saved, err)
	}
	f = startFhWith(t, f.opts)
	if got := f.turnsOf(f.authorisedClient()); got != 3.0 {
		t.Errorf("autopilotTurns %v after a restart, want 3", got)
	}
}
