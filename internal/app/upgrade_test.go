package app_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/philipsahli/fullharness/internal/app"
)

// The update button (#391): fh runs `brew upgrade --cask` for the cask of
// its Release channel, at once or when nothing runs any more. No test here
// runs the real Homebrew: TestMain puts a fake brew first on PATH.

// brewDispatcher is that fake brew. fh runs brew in its own folder, so the
// fake finds its test there, in the folder fake-brew (newFakeBrew); tests can
// then run in parallel on one PATH, as with the fake gh. An fh folder without
// fake-brew gets an error, which is what brew answers when Homebrew did not
// install fh, so a test never reaches the real brew by accident.
//
// The script is written once, before any test starts: a test that wrote its
// own script could run it while another test's fork still holds it open.
const brewDispatcher = `#!/bin/sh
if ! cd fake-brew 2>/dev/null; then
	echo "fake brew: this fh folder has no fake brew (see newFakeBrew)" >&2
	exit 1
fi
echo "$*" >>calls
echo "HOMEBREW_AUTO_UPDATE_SECS=$HOMEBREW_AUTO_UPDATE_SECS" >>env
case "$1" in
list)
	[ -e installed ] || exit 1
	# brew list --cask --versions fh prints "fh 0.4.0".
	if [ "$3" = "--versions" ]; then
		echo "$4 $(cat version 2>/dev/null || echo 0.3.0)"
	fi
	exit 0
	;;
upgrade)
	if [ -e hold ]; then
		while [ ! -e go ]; do sleep 0.02; done
	fi
	cat out 2>/dev/null
	code="$(cat exit 2>/dev/null || echo 0)"
	# A good upgrade installs the version in the file installs.
	[ "$code" = 0 ] && [ -e installs ] && cp installs version
	exit "$code"
	;;
esac
exit 1
`

func installBrewDispatcher() (func(), error) {
	dir, err := os.MkdirTemp("", "fh-brew-")
	if err != nil {
		return nil, err
	}
	if err := os.WriteFile(filepath.Join(dir, "brew"), []byte(brewDispatcher), 0o755); err != nil {
		return nil, err
	}
	brewDispatcherDir = dir
	if err := os.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH")); err != nil {
		return nil, err
	}
	return func() { _ = os.RemoveAll(dir) }, nil // a leftover temp dir is harmless
}

// brewDispatcherDir is the folder of the fake brew, for the test that takes
// brew off PATH.
var brewDispatcherDir string

// fakeBrew is the fake brew of one fh folder.
type fakeBrew struct {
	t   *testing.T
	dir string
}

// newFakeBrew gives the fh that will start in dir a Homebrew that has
// installed fh's cask and whose upgrade succeeds and installs 0.4.0, the
// release these tests announce.
func newFakeBrew(t *testing.T, dir string) *fakeBrew {
	t.Helper()
	b := &fakeBrew{t: t, dir: filepath.Join(dir, "fake-brew")}
	if err := os.Mkdir(b.dir, 0o755); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(b.dir, "installed"), "")
	b.installs("0.4.0")
	return b
}

// installs sets the version a good upgrade leaves installed. "" makes an
// upgrade install nothing: Homebrew's tap does not have the release yet.
func (b *fakeBrew) installs(version string) {
	b.t.Helper()
	path := filepath.Join(b.dir, "installs")
	if version == "" {
		if err := os.Remove(path); err != nil {
			b.t.Fatal(err)
		}
		return
	}
	writeFile(b.t, path, version)
}

// fails makes the next upgrades print output and exit with code.
func (b *fakeBrew) fails(code int, output string) {
	b.t.Helper()
	writeFile(b.t, filepath.Join(b.dir, "out"), output)
	writeFile(b.t, filepath.Join(b.dir, "exit"), fmt.Sprint(code))
}

// succeeds makes the next upgrades print output and exit 0.
func (b *fakeBrew) succeeds(output string) { b.fails(0, output) }

// hold makes an upgrade wait until the returned function is called. The
// test's cleanup calls it too, so no held brew outlives the test.
func (b *fakeBrew) hold() (release func()) {
	b.t.Helper()
	writeFile(b.t, filepath.Join(b.dir, "hold"), "")
	release = func() { writeFile(b.t, filepath.Join(b.dir, "go"), "") }
	b.t.Cleanup(release)
	return release
}

// lines are the lines the fake brew wrote to its file name: "calls" has the
// arguments of each run, "env" what fh set for it.
func (b *fakeBrew) lines(name string) []string {
	b.t.Helper()
	raw, err := os.ReadFile(filepath.Join(b.dir, name))
	if err != nil && !os.IsNotExist(err) {
		b.t.Fatal(err)
	}
	if len(raw) == 0 {
		return nil
	}
	return strings.Split(strings.TrimSpace(string(raw)), "\n")
}

// upgrades are the arguments of each `brew upgrade` fh ran.
func (b *fakeBrew) upgrades() []string {
	b.t.Helper()
	var out []string
	for _, call := range b.lines("calls") {
		if strings.HasPrefix(call, "upgrade") {
			out = append(out, call)
		}
	}
	return out
}

// updatingFh starts an fh of that version in dir that sees release v0.4.0,
// and waits for its Update notice. restarts gets a value each time fh asks
// to be started again after an upgrade.
func updatingFh(t *testing.T, dir, version string) (f *fh, c *http.Client, tab *websocket.Conn, restarts chan struct{}) {
	t.Helper()
	opts, notices := updateOptions(dir, version, newFakeReleases(t, rels("v0.4.0")))
	restarts = make(chan struct{}, 8)
	opts.Update.Restart = func() { restarts <- struct{}{} }
	f = startFhWith(t, opts)
	waitNotice(t, notices, "v0.4.0")
	c = f.authorisedClient()
	return f, c, f.connectTab(c), restarts
}

// agentConfig makes the "claude" Agent of the fh that will start in dir the
// fake agent running s.
func agentConfig(t *testing.T, dir string, s script) {
	t.Helper()
	raw, err := json.Marshal(s)
	if err != nil {
		t.Fatal(err)
	}
	writeConfig(t, dir, fmt.Sprintf("[agents.claude]\ncommand = [%q]\nenv = { FH_FAKE_SCRIPT = %q }\n", fakeAgentBin, raw))
}

// updateIn is the Update notice in a snapshot or an "update" event.
func updateIn(t *testing.T, ev map[string]any) map[string]any {
	t.Helper()
	notice, _ := ev["update"].(map[string]any)
	if notice == nil {
		t.Fatalf("update = %v, want an Update notice", ev["update"])
	}
	return notice
}

// waitUpdateStatus reads tab's events until an "update" event whose notice
// has that status ("" for a notice that offers the update), and returns the
// notice. Any other status on the way fails the test unless it is in via.
func waitUpdateStatus(t *testing.T, tab *websocket.Conn, status string, via ...string) map[string]any {
	t.Helper()
	for {
		ev := readEvent(t, tab)
		if ev["type"] != "update" {
			continue
		}
		notice := updateIn(t, ev)
		got, _ := notice["status"].(string)
		if got == status {
			return notice
		}
		ok := false
		for _, v := range via {
			ok = ok || v == got
		}
		if !ok {
			t.Fatalf("update status %q, want %q (by way of %v)", got, status, via)
		}
	}
}

func (f *fh) startUpdate(c *http.Client, when string) {
	f.t.Helper()
	if status, body := f.post(c, "/api/update/start", map[string]any{"version": "v0.4.0", "when": when}); status != http.StatusNoContent {
		f.t.Fatalf("start the update (%s): status %d (%v), want 204", when, status, body)
	}
}

func waitRestart(t *testing.T, restarts chan struct{}) {
	t.Helper()
	select {
	case <-restarts:
	case <-time.After(waitBudget):
		t.Fatal("fh never asked to be started again")
	}
}

func TestTheNoticeOfAnFhFromHomebrewOffersTheUpgrade(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	brew := newFakeBrew(t, dir)
	f, c, _, _ := updatingFh(t, dir, "v0.3.0")

	notice := updateIn(t, f.state(c))

	if notice["brew"] != true || notice["command"] != "brew upgrade --cask fh" {
		t.Errorf("notice %v, want brew and the command brew upgrade --cask fh", notice)
	}
	// fh asked Homebrew whether it installed the cask, and upgraded nothing.
	if calls := brew.lines("calls"); len(calls) == 0 || calls[0] != "list --cask fh" {
		t.Errorf("brew calls %q, want list --cask fh first", calls)
	}
	if got := brew.upgrades(); len(got) != 0 {
		t.Errorf("brew upgrades %q before any click, want none", got)
	}
}

// Homebrew is there, but it did not install fh: the user took the DMG.
func TestAnFhThatHomebrewDidNotInstallLinksToTheDMG(t *testing.T) {
	t.Parallel()
	f, c, _, restarts := updatingFh(t, t.TempDir(), "v0.3.0")

	notice := updateIn(t, f.state(c))

	if notice["brew"] != false {
		t.Errorf("notice %v, want brew false", notice)
	}
	// The DMG's name has no v; the tag in its folder has one (#393).
	if want := "https://github.com/philipsahli/fullharness/releases/download/v0.4.0/fh_0.4.0.dmg"; notice["dmg"] != want {
		t.Errorf("dmg link %v, want %s", notice["dmg"], want)
	}
	if status, body := f.post(c, "/api/update/start", map[string]any{"version": "v0.4.0", "when": "now"}); status != http.StatusConflict {
		t.Errorf("start without the cask: status %d (%v), want 409", status, body)
	}
	if len(restarts) != 0 {
		t.Error("fh asked to be started again without an upgrade")
	}
}

// Not parallel: it takes brew off PATH for the whole process.
func TestWithoutBrewOnPATHTheNoticeLinksToTheDMG(t *testing.T) {
	var kept []string
	for _, d := range filepath.SplitList(os.Getenv("PATH")) {
		if _, err := os.Stat(filepath.Join(d, "brew")); err != nil && d != brewDispatcherDir {
			kept = append(kept, d)
		}
	}
	t.Setenv("PATH", strings.Join(kept, string(os.PathListSeparator)))
	dir := t.TempDir()
	newFakeBrew(t, dir) // nothing finds it
	f, c, _, _ := updatingFh(t, dir, "v0.3.0")

	notice := updateIn(t, f.state(c))

	if notice["brew"] != false || !strings.HasSuffix(fmt.Sprint(notice["dmg"]), "/v0.4.0/fh_0.4.0.dmg") {
		t.Errorf("notice %v, want brew false and the link to the DMG", notice)
	}
	if status, body := f.post(c, "/api/update/start", map[string]any{"version": "v0.4.0", "when": "now"}); status != http.StatusConflict {
		t.Errorf("start without brew: status %d (%v), want 409", status, body)
	}
}

func TestUpdateNowRunsTheCaskOfTheReleaseChannel(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name, version, cask string
	}{
		{"a stable fh upgrades the cask fh", "0.3.0", "fh"},
		{"a beta fh upgrades the cask fh@beta", "0.4.0-beta.1", "fh@beta"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			brew := newFakeBrew(t, dir)
			f, c, tab, restarts := updatingFh(t, dir, tt.version)

			// Nothing runs, so one click updates.
			f.startUpdate(c, "now")

			waitUpdateStatus(t, tab, "upgrading")
			// After a good upgrade fh asks to be started again, as the new
			// release.
			waitRestart(t, restarts)
			if got, want := brew.upgrades(), []string{"upgrade --cask " + tt.cask}; len(got) != 1 || got[0] != want[0] {
				t.Errorf("brew upgrades %q, want %q", got, want)
			}
			// Homebrew looks for new casks once a day by itself; fh makes it
			// look now, or the upgrade would not see the release fh saw. A
			// value the developer set for their own brew stays.
			want := "HOMEBREW_AUTO_UPDATE_SECS=60"
			if own, set := os.LookupEnv("HOMEBREW_AUTO_UPDATE_SECS"); set {
				want = "HOMEBREW_AUTO_UPDATE_SECS=" + own
			}
			if env := brew.lines("env"); !slices.Contains(env, want) {
				t.Errorf("brew's environment %q, want %s for the upgrade", env, want)
			}
		})
	}
}

func TestAFailedUpgradeShowsBrewsOutputAndLeavesFhRunning(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	brew := newFakeBrew(t, dir)
	brew.fails(1, "==> Upgrading 1 outdated package\nError: Download failed: fh_0.4.0.dmg\n")
	f, c, tab, restarts := updatingFh(t, dir, "v0.3.0")

	f.startUpdate(c, "now")

	notice := waitUpdateStatus(t, tab, "failed", "upgrading")
	if out, _ := notice["output"].(string); !strings.Contains(out, "==> Upgrading 1 outdated package") || !strings.Contains(out, "Error: Download failed: fh_0.4.0.dmg") {
		t.Errorf("output %q, want what brew printed", out)
	}
	// fh still runs and still shows the failure to a tab that opens now.
	if got := updateIn(t, f.state(c)); got["status"] != "failed" || got["version"] != "v0.4.0" {
		t.Errorf("notice in the snapshot %v, want the failed update to v0.4.0", got)
	}
	if len(restarts) != 0 {
		t.Error("fh asked to be started again after a failed upgrade")
	}

	// Trying again runs brew again.
	brew.succeeds("fh was successfully upgraded!\n")
	f.startUpdate(c, "now")
	waitUpdateStatus(t, tab, "upgrading")
	waitRestart(t, restarts)
	if got := brew.upgrades(); len(got) != 2 {
		t.Errorf("brew upgrades %q, want two", got)
	}
}

// fh from a terminal has nobody to start it again: it says that the new
// release is installed and keeps running.
func TestWithoutARestartFhSaysTheReleaseIsInstalled(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	newFakeBrew(t, dir)
	opts, notices := updateOptions(dir, "v0.3.0", newFakeReleases(t, rels("v0.4.0")))
	f := startFhWith(t, opts)
	waitNotice(t, notices, "v0.4.0")
	c := f.authorisedClient()
	tab := f.connectTab(c)

	f.startUpdate(c, "now")

	waitUpdateStatus(t, tab, "updated", "upgrading")
	if got := updateIn(t, f.state(c)); got["status"] != "updated" {
		t.Errorf("notice in the snapshot %v, want updated", got)
	}
}

// workingSession starts a Session in a new Project, whose first turn the
// test holds with a turnGate in the Agent script, and waits until it is Working.
func workingSession(t *testing.T, f *fh, c *http.Client, tab *websocket.Conn) (id string) {
	t.Helper()
	repo := realPath(t, newRepo(t, t.TempDir(), "shop"))
	f.addProject(c, repo)
	id = f.startSession(c, map[string]any{"project": repo, "worktree": repo, "agent": "claude", "prompt": "long"})
	waitState(t, tab, id, "working")
	return id
}

func TestUpdateWhenNothingRunsWaitsForAWorkingSessionButNotForAnUnreadTurn(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	brew := newFakeBrew(t, dir)
	gate, openGate := turnGate(t)
	agentConfig(t, dir, script{"default": []any{map[string]any{"waitFile": gate}, map[string]any{"say": "Done."}}})
	f, c, tab, restarts := updatingFh(t, dir, "v0.3.0")
	workingSession(t, f, c, tab)

	f.startUpdate(c, "nothing-runs")

	// The banner says that fh waits; the Session works on.
	waitUpdateStatus(t, tab, "waiting")
	if got := updateIn(t, f.state(c)); got["status"] != "waiting" {
		t.Errorf("notice in the snapshot %v, want waiting", got)
	}
	if got := brew.upgrades(); len(got) != 0 {
		t.Errorf("brew upgrades %q while a Session works, want none", got)
	}

	// The turn ends and nobody looks: the Session is Waiting with a
	// finished turn, which holds nothing back. An update cuts no work
	// there.
	openGate()
	waitUpdateStatus(t, tab, "upgrading")
	waitRestart(t, restarts)
	if got := brew.upgrades(); len(got) != 1 || got[0] != "upgrade --cask fh" {
		t.Errorf("brew upgrades %q, want one of the cask fh", got)
	}
	// The Quit warning's list still has the Session: a quit takes its
	// unread turn away.
	if sessions := objects(t, f.running(c), "sessions"); len(sessions) != 1 || sessions[0]["state"] != "waiting" {
		t.Errorf("running Sessions %v, want the Waiting one still listed", sessions)
	}
}

func TestUpdateWhenNothingRunsWaitsForAnOpenPermissionRequest(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	brew := newFakeBrew(t, dir)
	agentConfig(t, dir, askScript(nil))
	f, _, _, restarts := updatingFh(t, dir, "v0.3.0")
	c, tab, id, req := askAndWait(t, f)

	f.startUpdate(c, "nothing-runs")
	waitUpdateStatus(t, tab, "waiting")

	// The Agent waits for an answer in the middle of its turn. That the
	// update holds is read from the order of the events: "waiting" came,
	// and "upgrading" comes only after the answer.
	if s := f.sessionDetail(c, id); s["state"] != "waiting" || s["waiting"] != "permission" {
		t.Fatalf("Session %v, want Waiting on a permission request", s)
	}
	if got := brew.upgrades(); len(got) != 0 {
		t.Errorf("brew upgrades %q while a permission request is open, want none", got)
	}
	if status, body := f.answer(c, req["id"].(string), "deny"); status >= 300 {
		t.Fatalf("answer: status %d (%v)", status, body)
	}

	waitUpdateStatus(t, tab, "upgrading")
	waitRestart(t, restarts)
}

func TestUpdateWhenNothingRunsWithNothingRunningUpdatesAtOnce(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	brew := newFakeBrew(t, dir)
	f, c, tab, restarts := updatingFh(t, dir, "v0.3.0")

	f.startUpdate(c, "nothing-runs")

	waitUpdateStatus(t, tab, "upgrading", "waiting")
	waitRestart(t, restarts)
	if got := brew.upgrades(); len(got) != 1 {
		t.Errorf("brew upgrades %q, want one", got)
	}
}

func TestCancelEndsTheWait(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	brew := newFakeBrew(t, dir)
	gate, openGate := turnGate(t)
	agentConfig(t, dir, script{"default": []any{map[string]any{"waitFile": gate}, map[string]any{"say": "Done."}}})
	f, c, tab, restarts := updatingFh(t, dir, "v0.3.0")
	id := workingSession(t, f, c, tab)
	f.startUpdate(c, "nothing-runs")
	waitUpdateStatus(t, tab, "waiting")

	if status, body := f.post(c, "/api/update/cancel", map[string]any{"version": "v0.4.0"}); status != http.StatusNoContent {
		t.Fatalf("cancel: status %d (%v), want 204", status, body)
	}

	// The banner offers the update again.
	waitUpdateStatus(t, tab, "")
	// Nothing left to cancel.
	if status, body := f.post(c, "/api/update/cancel", map[string]any{"version": "v0.4.0"}); status != http.StatusConflict {
		t.Errorf("second cancel: status %d (%v), want 409", status, body)
	}
	// The turn ends and fh does not update. That nothing happens is read
	// from brew's calls after the next upgrade: it is the only one.
	openGate()
	waitEnded(t, tab, id)
	f.startUpdate(c, "now")
	waitRestart(t, restarts)
	if got := brew.upgrades(); len(got) != 1 {
		t.Errorf("brew upgrades %q, want only the one after the cancel", got)
	}
}

// Dismiss and Skip answer the notice as a whole, so they end the wait too.
func TestDismissEndsTheWait(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	brew := newFakeBrew(t, dir)
	gate, openGate := turnGate(t)
	agentConfig(t, dir, script{"default": []any{map[string]any{"waitFile": gate}, map[string]any{"say": "Done."}}})
	f, c, tab, _ := updatingFh(t, dir, "v0.3.0")
	id := workingSession(t, f, c, tab)
	f.startUpdate(c, "nothing-runs")
	waitUpdateStatus(t, tab, "waiting")

	if status, body := f.post(c, "/api/update/dismiss", map[string]any{"version": "v0.4.0"}); status != http.StatusNoContent {
		t.Fatalf("dismiss: status %d (%v), want 204", status, body)
	}

	if got := waitUpdateEvent(t, tab); got != "" {
		t.Errorf("update event after dismiss = %q, want none", got)
	}
	openGate()
	waitEnded(t, tab, id)
	// The user looks, which sends one more Session event after the turn's
	// end; fh looks at the wait on each of them.
	f.viewing(c, id, "tab-1", true)
	waitState(t, tab, id, "idle")
	if got := noticeIn(t, f.state(c)); got != "" {
		t.Errorf("Update notice after dismiss = %q, want none", got)
	}
	if got := brew.upgrades(); len(got) != 0 {
		t.Errorf("brew upgrades %q after a dismiss, want none", got)
	}
}

// brew exits 0 and installs nothing when its tap does not list the release
// yet. fh reads the installed version, so it does not start again as the
// old release and offer the same update.
func TestAnUpgradeThatInstalledNothingSaysHomebrewDoesNotHaveTheReleaseYet(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	brew := newFakeBrew(t, dir)
	brew.installs("")
	brew.succeeds("Warning: Not upgrading fh, the latest version is already installed\n")
	f, c, tab, restarts := updatingFh(t, dir, "v0.3.0")

	f.startUpdate(c, "now")

	waitUpdateStatus(t, tab, "not-yet", "upgrading")
	if got := updateIn(t, f.state(c)); got["status"] != "not-yet" || got["version"] != "v0.4.0" {
		t.Errorf("notice in the snapshot %v, want not-yet for v0.4.0", got)
	}
	if len(restarts) != 0 {
		t.Error("fh asked to be started again as the old release")
	}
	if calls := brew.lines("calls"); calls[len(calls)-1] != "list --cask --versions fh" {
		t.Errorf("brew calls %q, want list --cask --versions fh after the upgrade", calls)
	}

	// Later the tap has it: Try again updates.
	brew.installs("0.4.0")
	f.startUpdate(c, "now")
	waitUpdateStatus(t, tab, "upgrading")
	waitRestart(t, restarts)
}

// While brew runs fh takes no new work: the restart would cut it.
func TestWhileBrewRunsFhRefusesANewSessionAndANewMessage(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	brew := newFakeBrew(t, dir)
	brew.fails(1, "Error: no network\n")
	release := brew.hold()
	agentConfig(t, dir, script{"default": []any{map[string]any{"say": "Done."}}})
	f, c, tab, _ := updatingFh(t, dir, "v0.3.0")
	repo := realPath(t, newRepo(t, t.TempDir(), "shop"))
	f.addProject(c, repo)
	id := f.startSession(c, map[string]any{"project": repo, "worktree": repo, "agent": "claude"})
	waitState(t, tab, id, "idle")
	f.startUpdate(c, "now")
	waitUpdateStatus(t, tab, "upgrading")

	const why = "fh is updating and restarts in a moment"
	if status, body := f.post(c, "/api/sessions", map[string]any{"project": repo, "branch": "second", "agent": "claude"}); status != http.StatusConflict || body["error"] != why {
		t.Errorf("new Session while brew runs: status %d (%v), want 409 %q", status, body, why)
	}
	if status, body := f.post(c, "/api/sessions/"+id+"/prompt", map[string]string{"text": "go"}); status != http.StatusConflict || body["error"] != why {
		t.Errorf("new message while brew runs: status %d (%v), want 409 %q", status, body, why)
	}
	if n := len(objects(t, f.state(c), "sessions")); n != 1 {
		t.Errorf("%d Sessions, want the one from before the update", n)
	}

	// The upgrade fails: fh takes work again.
	release()
	waitUpdateStatus(t, tab, "failed")
	if status, body := f.post(c, "/api/sessions/"+id+"/prompt", map[string]string{"text": "go"}); status != http.StatusAccepted {
		t.Errorf("new message after the failed upgrade: status %d (%v), want 202", status, body)
	}
	f.startSession(c, map[string]any{"project": repo, "branch": "second", "agent": "claude"})
}

// While brew runs Autopilot starts no turn, and says why.
func TestWhileBrewRunsAutopilotStartsNoTurn(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	brew := newFakeBrew(t, dir)
	brew.fails(1, "Error: no network\n")
	release := brew.hold()
	gate, openGate := turnGate(t)
	t.Cleanup(openGate)
	opts := autopilotOptions(t, dir, script{"default": []any{map[string]any{"waitFile": gate}, map[string]any{"say": "Which labels?"}}}, `echo '{"is_error":false,"result":"asking","total_cost_usd":0,"usage":{}}'`)
	notices := make(chan string, 64)
	opts.Version = "v0.3.0"
	opts.Update = app.UpdateOptions{ReleasesURL: newFakeReleases(t, rels("v0.4.0")).url, Timeout: time.Hour, Notice: func(v string) { notices <- v }}
	f := startFhWith(t, opts)
	waitNotice(t, notices, "v0.4.0")
	c := f.authorisedClient()
	repo := realPath(t, newRepo(t, t.TempDir(), "shop"))
	scratch(t, repo, "login/spec.md", nowSpec("Login"))
	scratch(t, repo, "login/issues/01-form.md", ticket("01", "Login form", "ready-for-agent", "None"))
	f.addProject(c, repo)
	tab := f.connectTab(c)
	f.startUpdate(c, "now")
	waitUpdateStatus(t, tab, "upgrading")

	f.setAutopilot(c, repo, true)

	// Idle with the reason, not running: Ticket 01 is Startable, and
	// Autopilot looks every 50 ms.
	if st := waitStatus(t, tab, "login", "idle"); st["reason"] != "updating" {
		t.Errorf("Autopilot status %v, want idle because fh is updating", st)
	}
	if got := f.autopilotSessions(c); len(got) != 0 {
		t.Errorf("Autopilot Sessions %v while brew runs, want none", got)
	}

	// The upgrade fails: Autopilot goes on at its next look.
	release()
	waitStatus(t, tab, "login", "running")
	if got := brew.upgrades(); len(got) != 1 {
		t.Errorf("brew upgrades %q, want one", got)
	}
}

func TestStartRefusesWhatItCanNotDo(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	brew := newFakeBrew(t, dir)
	release := brew.hold()
	f, c, tab, restarts := updatingFh(t, dir, "v0.3.0")

	for name, body := range map[string]map[string]any{
		"another version": {"version": "v0.5.0", "when": "now"},
		"no version":      {"when": "now"},
	} {
		if status, _ := f.post(c, "/api/update/start", body); status != http.StatusConflict && status != http.StatusBadRequest {
			t.Errorf("start with %s: status %d, want 409 or 400", name, status)
		}
	}
	if status, _ := f.post(c, "/api/update/start", map[string]any{"version": "v0.4.0", "when": "tomorrow"}); status != http.StatusBadRequest {
		t.Errorf("start with when = tomorrow: status %d, want 400", status)
	}

	// While brew runs, a second start, a Dismiss and a Skip are refused:
	// the upgrade can't be taken back.
	f.startUpdate(c, "now")
	waitUpdateStatus(t, tab, "upgrading")
	for _, path := range []string{"/api/update/start", "/api/update/dismiss", "/api/update/skip", "/api/update/cancel"} {
		if status, body := f.post(c, path, map[string]any{"version": "v0.4.0", "when": "now"}); status != http.StatusConflict {
			t.Errorf("%s while brew runs: status %d (%v), want 409", path, status, body)
		}
	}
	release()
	waitRestart(t, restarts)
	if got := brew.upgrades(); len(got) != 1 {
		t.Errorf("brew upgrades %q, want one", got)
	}
}
