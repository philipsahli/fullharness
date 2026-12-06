package app_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/philipsahli/fullharness/internal/app"
)

// The Update notice (#390): fh asks a Releases server for the releases of
// its Release channel and tells the UI and the menu-bar menu when one is
// newer. No test here calls GitHub: fh checks only when Options.Update names
// a Releases URL, and these tests name a server on 127.0.0.1.

// fakeReleases answers like GitHub's "list releases" API.
type fakeReleases struct {
	url string
	// hits gets one value per request, when the request arrives.
	hits chan struct{}

	mu     sync.Mutex
	list   []map[string]any
	status int
	gate   chan struct{} // not nil: an answer waits until it is closed
}

// rel is a release as GitHub lists it. GitHub marks a release with a
// prerelease tag as a prerelease when GoReleaser publishes it.
func rel(tag string) map[string]any {
	return map[string]any{"tag_name": tag, "prerelease": strings.Contains(tag, "-"), "draft": false}
}

func rels(tags ...string) []map[string]any {
	list := []map[string]any{}
	for _, tag := range tags {
		list = append(list, rel(tag))
	}
	return list
}

func newFakeReleases(t *testing.T, list []map[string]any) *fakeReleases {
	t.Helper()
	r := &fakeReleases{hits: make(chan struct{}, 4096), list: list, status: http.StatusOK}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		r.hits <- struct{}{}
		r.mu.Lock()
		list, status, gate := r.list, r.status, r.gate
		r.mu.Unlock()
		if gate != nil {
			select {
			case <-gate:
			case <-req.Context().Done(): // fh gave up, or stopped
				return
			}
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_ = json.NewEncoder(w).Encode(list) // fh may have gone away; the test fails on what it waits for
	}))
	t.Cleanup(srv.Close)
	r.url = srv.URL
	return r
}

func (r *fakeReleases) set(list []map[string]any) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.list = list
}

// hold makes every answer wait until the returned function is called.
func (r *fakeReleases) hold() (release func()) {
	gate := make(chan struct{})
	r.mu.Lock()
	r.gate = gate
	r.mu.Unlock()
	return sync.OnceFunc(func() { close(gate) })
}

// waitChecks waits until fh has asked n more times.
func (r *fakeReleases) waitChecks(t *testing.T, n int) {
	t.Helper()
	for range n {
		select {
		case <-r.hits:
		case <-time.After(waitBudget):
			t.Fatal("fh never asked the Releases server")
		}
	}
}

// often is a check interval for tests that wait for a later check. fh runs
// its checks one after the other, so once the Releases server has seen two
// more requests, fh has finished with the answer to the first.
const often = 20 * time.Millisecond

// updateOptions are Options for an fh of that version that checks r. The
// channel gets what fh tells the menu-bar menu: the version of the Update
// notice, or "" when there is none any more.
func updateOptions(dir, version string, r *fakeReleases) (app.Options, chan string) {
	notices := make(chan string, 64)
	opts := appOptions(dir)
	opts.Version = version
	opts.Update = app.UpdateOptions{
		ReleasesURL: r.url,
		// No test expects an answer within a time: a check ends when the
		// fake answers, however loaded the machine is.
		Timeout: time.Hour,
		Notice:  func(version string) { notices <- version },
	}
	return opts, notices
}

func waitNotice(t *testing.T, notices chan string, want string) {
	t.Helper()
	select {
	case got := <-notices:
		if got != want {
			t.Fatalf("fh told the menu-bar menu %q, want %q", got, want)
		}
	case <-time.After(waitBudget):
		t.Fatalf("fh never told the menu-bar menu %q", want)
	}
}

// noticeIn is the version of the Update notice in a snapshot or an "update"
// event, "" when it has none.
func noticeIn(t *testing.T, ev map[string]any) string {
	t.Helper()
	raw, present := ev["update"]
	if !present {
		t.Fatalf("%v has no update field", ev)
	}
	if raw == nil {
		return ""
	}
	version, _ := raw.(map[string]any)["version"].(string)
	if version == "" {
		t.Fatalf("update = %v, want a version or null", raw)
	}
	return version
}

// waitUpdateEvent reads tab's events until an "update" event.
func waitUpdateEvent(t *testing.T, tab *websocket.Conn) string {
	t.Helper()
	for {
		ev := readEvent(t, tab)
		if ev["type"] == "update" {
			return noticeIn(t, ev)
		}
	}
}

func TestTheUpdateNoticeFollowsTheReleaseChannel(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name     string
		version  string
		releases []map[string]any
		want     string // "" for no Update notice
	}{
		{"stable sees a newer normal release", "v0.3.0", rels("v0.3.1"), "v0.3.1"},
		{"stable takes the newest, whatever the order of the list", "v0.3.0", rels("v0.3.1", "v0.10.0", "v0.4.0"), "v0.10.0"},
		{"stable sees no prerelease", "v0.3.0", rels("v0.4.0-beta.1", "v0.3.1"), "v0.3.1"},
		{"stable with only a newer prerelease gets nothing", "v0.3.0", rels("v0.4.0-beta.1", "v0.3.0", "v0.2.0"), ""},
		{"stable as GoReleaser stamps it, without the v", "0.3.0", rels("v0.3.1"), "v0.3.1"},
		{"stable on the newest release gets nothing", "v0.3.1", rels("v0.3.1", "v0.3.0"), ""},
		{"stable ignores a release GitHub marks as a prerelease", "v0.3.0",
			[]map[string]any{{"tag_name": "v0.4.0", "prerelease": true, "draft": false}}, ""},
		{"stable ignores a draft", "v0.3.0",
			[]map[string]any{{"tag_name": "v0.4.0", "prerelease": false, "draft": true}}, ""},
		{"beta sees a newer prerelease", "v0.3.0-beta.2", rels("v0.3.0-beta.3", "v0.2.9"), "v0.3.0-beta.3"},
		{"beta sees a normal release", "v0.3.0-beta.2", rels("v0.3.0", "v0.2.9"), "v0.3.0"},
		{"beta takes the normal release over its own prereleases", "v0.3.0-beta.2", rels("v0.3.0-beta.3", "v0.3.0"), "v0.3.0"},
		{"beta takes a prerelease of the next release over a normal release", "0.3.0-beta.2", rels("v0.3.0", "v0.4.0-beta.1"), "v0.4.0-beta.1"},
		{"beta counts prerelease numbers as numbers", "v0.3.0-beta.2", rels("v0.3.0-beta.9", "v0.3.0-beta.10"), "v0.3.0-beta.10"},
		{"beta on the newest prerelease gets nothing", "v0.3.0-beta.2", rels("v0.3.0-beta.2", "v0.3.0-beta.1", "v0.2.9"), ""},
		{"a tag that is no release is skipped", "v0.3.0", rels("nightly", "v0.3.1"), "v0.3.1"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			releases := newFakeReleases(t, tt.releases)
			opts, notices := updateOptions(t.TempDir(), tt.version, releases)
			if tt.want == "" {
				opts.Update.Interval = often
			}
			f := startFhWith(t, opts)

			if tt.want != "" {
				waitNotice(t, notices, tt.want)
			} else {
				releases.waitChecks(t, 2)
			}

			if got := noticeIn(t, f.state(f.authorisedClient())); got != tt.want {
				t.Errorf("Update notice in the snapshot = %q, want %q", got, tt.want)
			}
			if tt.want == "" && len(notices) > 0 {
				t.Errorf("fh told the menu-bar menu %q, want nothing", <-notices)
			}
		})
	}
}

// A source build has no Release channel (ADR 0011): no release is its update.
func TestASourceBuildNeverChecksForReleases(t *testing.T) {
	t.Parallel()
	for _, version := range []string{"", "v0.2.2-69-gbe55a39", "v0.3.0-dirty"} {
		t.Run(version, func(t *testing.T) {
			t.Parallel()
			releases := newFakeReleases(t, rels("v9.0.0"))
			opts, _ := updateOptions(t.TempDir(), version, releases)
			f := startFhWith(t, opts)

			if got := noticeIn(t, f.state(f.authorisedClient())); got != "" {
				t.Errorf("Update notice = %q, want none", got)
			}
			// Stopping waits for fh's background work, so a check that had
			// started would have reached the server by now.
			f.stop()
			if n := len(releases.hits); n != 0 {
				t.Errorf("a source build asked the Releases server %d times, want 0", n)
			}
		})
	}
}

func TestUpdateCheckOffInConfigNeverAsksTheReleasesServer(t *testing.T) {
	t.Parallel()
	releases := newFakeReleases(t, rels("v9.0.0"))
	dir := t.TempDir()
	writeConfig(t, dir, "update_check = false\n")
	opts, _ := updateOptions(dir, "v0.3.0", releases)
	f := startFhWith(t, opts)

	if got := noticeIn(t, f.state(f.authorisedClient())); got != "" {
		t.Errorf("Update notice = %q, want none", got)
	}
	f.stop() // waits for fh's background work
	if n := len(releases.hits); n != 0 {
		t.Errorf("fh asked the Releases server %d times with update_check = false, want 0", n)
	}
}

// Without a Releases URL fh has nowhere to ask. Every other test in this
// package starts fh that way, which is what keeps them away from GitHub.
func TestFhWithoutAReleasesURLShowsNoUpdateNotice(t *testing.T) {
	t.Parallel()
	opts := appOptions(t.TempDir())
	opts.Version = "v0.3.0"
	f := startFhWith(t, opts)

	if got := noticeIn(t, f.state(f.authorisedClient())); got != "" {
		t.Errorf("Update notice = %q, want none", got)
	}
}

func TestAnOpenTabGetsTheUpdateNoticeAsAnEvent(t *testing.T) {
	t.Parallel()
	releases := newFakeReleases(t, rels("v0.4.0"))
	answer := releases.hold() // until the tab is connected
	t.Cleanup(answer)
	opts, _ := updateOptions(t.TempDir(), "v0.3.0", releases)
	f := startFhWith(t, opts)
	tab := f.connectTab(f.authorisedClient())

	answer()

	if got := waitUpdateEvent(t, tab); got != "v0.4.0" {
		t.Errorf("update event = %q, want v0.4.0", got)
	}
}

// The check runs in the background: fh starts and serves while the Releases
// server has not answered.
func TestASlowReleasesServerDoesNotHoldUpTheStart(t *testing.T) {
	t.Parallel()
	releases := newFakeReleases(t, rels("v0.4.0"))
	answer := releases.hold()
	t.Cleanup(answer)
	opts, notices := updateOptions(t.TempDir(), "v0.3.0", releases)

	f := startFhWith(t, opts)
	releases.waitChecks(t, 1) // the check is on its way, and held

	if got := noticeIn(t, f.state(f.authorisedClient())); got != "" {
		t.Errorf("Update notice before the answer = %q, want none", got)
	}
	answer()
	waitNotice(t, notices, "v0.4.0")
}

// A Releases server that never answers: fh gives up after its timeout and
// asks again at the next check.
func TestACheckThatGetsNoAnswerEndsAfterItsTimeout(t *testing.T) {
	t.Parallel()
	releases := newFakeReleases(t, rels("v0.4.0"))
	answer := releases.hold()
	t.Cleanup(answer)
	opts, notices := updateOptions(t.TempDir(), "v0.3.0", releases)
	opts.Update.Timeout = 50 * time.Millisecond
	opts.Update.Interval = often
	f := startFhWith(t, opts)

	// A second request means fh gave the first one up: it runs one check at
	// a time.
	releases.waitChecks(t, 2)
	if got := noticeIn(t, f.state(f.authorisedClient())); got != "" {
		t.Errorf("Update notice with no answer = %q, want none", got)
	}

	answer()
	waitNotice(t, notices, "v0.4.0")
}

func TestAFailedCheckShowsNoNoticeAndLogsOneLine(t *testing.T) {
	t.Parallel()
	releases := newFakeReleases(t, rels("v0.4.0"))
	releases.mu.Lock()
	releases.status = http.StatusInternalServerError
	releases.mu.Unlock()
	opts, notices := updateOptions(t.TempDir(), "v0.3.0", releases)
	f := startFhWith(t, opts)

	releases.waitChecks(t, 1)
	// fh still serves.
	if got := noticeIn(t, f.state(f.authorisedClient())); got != "" {
		t.Errorf("Update notice after a failed check = %q, want none", got)
	}
	f.stop() // waits for the check to end
	if len(notices) > 0 {
		t.Errorf("fh told the menu-bar menu %q after a failed check", <-notices)
	}
	log, err := os.ReadFile(filepath.Join(opts.Dir, "fh.log"))
	if err != nil {
		t.Fatal(err)
	}
	if n := strings.Count(string(log), "update check failed"); n != 1 {
		t.Errorf("fh.log has %d \"update check failed\" lines, want 1:\n%s", n, log)
	}
}

// fh checks again every Interval (24 hours unless a test sets it), so an fh
// that runs for days still learns of a release.
func TestALaterCheckFindsAReleaseThatCameOutSinceTheStart(t *testing.T) {
	t.Parallel()
	releases := newFakeReleases(t, rels("v0.3.0"))
	opts, notices := updateOptions(t.TempDir(), "v0.3.0", releases)
	opts.Update.Interval = often
	f := startFhWith(t, opts)
	releases.waitChecks(t, 2)
	if got := noticeIn(t, f.state(f.authorisedClient())); got != "" {
		t.Fatalf("Update notice = %q, want none yet", got)
	}

	releases.set(rels("v0.3.1", "v0.3.0"))

	waitNotice(t, notices, "v0.3.1")
}

func TestDismissHidesTheUpdateNoticeUntilTheNextLaunch(t *testing.T) {
	t.Parallel()
	releases := newFakeReleases(t, rels("v0.4.0"))
	opts, notices := updateOptions(t.TempDir(), "v0.3.0", releases)
	opts.Update.Interval = often
	f := startFhWith(t, opts)
	waitNotice(t, notices, "v0.4.0")
	c := f.authorisedClient()
	tab := f.connectTab(c)

	if status, body := f.post(c, "/api/update/dismiss", map[string]any{"version": "v0.4.0"}); status != http.StatusNoContent {
		t.Fatalf("dismiss: status %d (%v), want 204", status, body)
	}

	// The banner in every tab and the menu-bar item go together.
	if got := waitUpdateEvent(t, tab); got != "" {
		t.Errorf("update event after dismiss = %q, want none", got)
	}
	waitNotice(t, notices, "")
	// Later checks find the same release and leave it hidden.
	releases.waitChecks(t, 2)
	releases.waitChecks(t, 2)
	if got := noticeIn(t, f.state(c)); got != "" {
		t.Errorf("Update notice after dismiss = %q, want none", got)
	}
	if len(notices) > 0 {
		t.Errorf("fh told the menu-bar menu %q after dismiss, want nothing more", <-notices)
	}

	f.stop()
	startFhWith(t, opts)
	waitNotice(t, notices, "v0.4.0")
}

// A dismissed notice gives way to a release that is newer still.
func TestANewerReleaseShowsAfterADismiss(t *testing.T) {
	t.Parallel()
	releases := newFakeReleases(t, rels("v0.4.0"))
	opts, notices := updateOptions(t.TempDir(), "v0.3.0", releases)
	opts.Update.Interval = often
	f := startFhWith(t, opts)
	waitNotice(t, notices, "v0.4.0")
	if status, body := f.post(f.authorisedClient(), "/api/update/dismiss", map[string]any{"version": "v0.4.0"}); status != http.StatusNoContent {
		t.Fatalf("dismiss: status %d (%v), want 204", status, body)
	}
	waitNotice(t, notices, "")

	releases.set(rels("v0.4.1", "v0.4.0"))

	waitNotice(t, notices, "v0.4.1")
}

func TestSkipThisVersionSurvivesARestartAndANewerReleaseStillShows(t *testing.T) {
	t.Parallel()
	releases := newFakeReleases(t, rels("v0.4.0"))
	opts, notices := updateOptions(t.TempDir(), "v0.3.0", releases)
	opts.Update.Interval = often
	f := startFhWith(t, opts)
	waitNotice(t, notices, "v0.4.0")
	c := f.authorisedClient()
	tab := f.connectTab(c)

	if status, body := f.post(c, "/api/update/skip", map[string]any{"version": "v0.4.0"}); status != http.StatusNoContent {
		t.Fatalf("skip: status %d (%v), want 204", status, body)
	}

	if got := waitUpdateEvent(t, tab); got != "" {
		t.Errorf("update event after skip = %q, want none", got)
	}
	waitNotice(t, notices, "")
	f.stop()

	restarted := startFhWith(t, opts)
	releases.waitChecks(t, 2)
	releases.waitChecks(t, 2)
	if got := noticeIn(t, restarted.state(restarted.authorisedClient())); got != "" {
		t.Errorf("Update notice for the skipped version after a restart = %q, want none", got)
	}
	if len(notices) > 0 {
		t.Errorf("fh told the menu-bar menu %q about the skipped version", <-notices)
	}

	releases.set(rels("v0.4.1", "v0.4.0"))

	waitNotice(t, notices, "v0.4.1")
}

// An fh from before the Update notice would drop the skipped version on its
// next save, and the user would see the notice again after going back to a
// newer fh. The higher schema_version makes the older fh refuse the file
// instead (#383).
func TestTheSkippedVersionIsSavedUnderSchemaVersion2(t *testing.T) {
	t.Parallel()
	releases := newFakeReleases(t, rels("v0.4.0"))
	opts, notices := updateOptions(t.TempDir(), "v0.3.0", releases)
	f := startFhWith(t, opts)
	waitNotice(t, notices, "v0.4.0")

	if status, body := f.post(f.authorisedClient(), "/api/update/skip", map[string]any{"version": "v0.4.0"}); status != http.StatusNoContent {
		t.Fatalf("skip: status %d (%v), want 204", status, body)
	}
	f.stop()

	fields := stateFields(t, filepath.Join(opts.Dir, "state.json"))
	if got := string(fields["skippedVersion"]); got != `"v0.4.0"` {
		t.Errorf("state.json skippedVersion = %s, want \"v0.4.0\"", got)
	}
	if got := schemaVersion(t, fields); got < 2 {
		t.Errorf("schema_version = %d, want 2 or more: an fh that writes 1 drops skippedVersion", got)
	}
}

// Dismiss and Skip name the version the user saw. When fh shows another
// notice by then, or none, the command changes nothing.
func TestDismissAndSkipRefuseAVersionThatIsNotTheNotice(t *testing.T) {
	t.Parallel()
	releases := newFakeReleases(t, rels("v0.4.0"))
	opts, notices := updateOptions(t.TempDir(), "v0.3.0", releases)
	f := startFhWith(t, opts)
	waitNotice(t, notices, "v0.4.0")
	c := f.authorisedClient()

	for _, path := range []string{"/api/update/dismiss", "/api/update/skip"} {
		for _, body := range []map[string]any{{"version": "v0.3.9"}, {}} {
			if status, _ := f.post(c, path, body); status < 400 || status >= 500 {
				t.Errorf("POST %s %v: status %d, want a refusal", path, body, status)
			}
		}
	}

	if got := noticeIn(t, f.state(c)); got != "v0.4.0" {
		t.Errorf("Update notice after the refused commands = %q, want v0.4.0", got)
	}
}
