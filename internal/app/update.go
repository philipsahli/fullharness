package app

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"sync"
	"time"

	"github.com/philipsahli/fullharness/internal/server"
	"github.com/philipsahli/fullharness/internal/state"
	"github.com/philipsahli/fullharness/internal/version"
)

// The Update notice (#390, ADR 0011): fh asks the Releases server at launch
// and every 24 hours whether its Release channel has a newer release. When
// it has, every tab shows a banner and the macOS app's menu-bar menu an item,
// both until the user dismisses the banner (hidden until the next launch) or
// skips that version (saved in state.json). fh installs nothing itself.

// DefaultReleasesURL lists fh's releases. cmd/fh passes it; Start itself
// asks nobody unless Options.Update names a URL, so a test that sets none
// can't reach GitHub.
const DefaultReleasesURL = "https://api.github.com/repos/philipsahli/fullharness/releases"

// DefaultUpdateInterval is how often a running fh asks again (ADR 0011).
const DefaultUpdateInterval = 24 * time.Hour

// DefaultUpdateTimeout bounds one check, so a Releases server that never
// answers costs one waiting goroutine for ten seconds and nothing else.
const DefaultUpdateTimeout = 10 * time.Second

// maxReleasesBody is how much of the server's answer fh reads. GitHub's
// first page of 30 releases with their notes stays far below it.
const maxReleasesBody = 8 << 20

// UpdateOptions configure the Update notice.
type UpdateOptions struct {
	// ReleasesURL answers like GitHub's "list releases" API. "" means fh
	// never checks. update_check = false in config.toml turns the check off
	// too, and a source build never checks: it has no Release channel.
	ReleasesURL string
	// Interval is the time between two checks; zero means
	// DefaultUpdateInterval.
	Interval time.Duration
	// Timeout bounds one check; zero means DefaultUpdateTimeout.
	Timeout time.Duration
	// Notice is told the release of the Update notice each time it changes:
	// its tag, or "" when there is none any more. The macOS app shows and
	// hides its menu-bar item with it. It must return at once. nil means
	// nobody is told.
	Notice func(version string)
}

// updateNotice is the "update" field of the snapshot and of the "update"
// event; a nil pointer encodes as null, which is no notice.
type updateNotice struct {
	Version string `json:"version"` // the release's tag, such as v0.4.0
}

// updates holds what the last check found and what the user did with it.
type updates struct {
	opts      UpdateOptions
	current   string // this fh's version
	state     *state.Store
	log       *slog.Logger
	broadcast func(ev any)

	// mu also orders what tabs and the menu-bar menu are told: telling them
	// happens under it, so two changes can't arrive the wrong way round.
	mu        sync.Mutex
	latest    string // the newest release the last good check found, "" when none is newer
	dismissed string // the release whose notice the user dismissed in this launch
	told      string // the notice as tabs and the menu-bar menu last heard it
}

// newUpdates returns the Update notice of an fh that reports version
// current. check is false when config.toml turns the check off.
func newUpdates(opts UpdateOptions, check bool, current string, st *state.Store, log *slog.Logger, broadcast func(ev any)) *updates {
	if !check {
		opts.ReleasesURL = ""
	}
	if opts.Interval == 0 {
		opts.Interval = DefaultUpdateInterval
	}
	if opts.Timeout == 0 {
		opts.Timeout = DefaultUpdateTimeout
	}
	return &updates{opts: opts, current: current, state: st, log: log, broadcast: broadcast}
}

// notice is the Update notice to show now, nil when there is none.
func (u *updates) notice() *updateNotice {
	u.mu.Lock()
	defer u.mu.Unlock()
	if v := u.visible(); v != "" {
		return &updateNotice{Version: v}
	}
	return nil
}

// visible is the release to show a notice for, "" for none. The caller
// holds u.mu.
func (u *updates) visible() string {
	if u.latest == u.dismissed || u.latest == u.state.SkippedVersion() {
		return ""
	}
	return u.latest
}

// tell sends the notice to every tab and to Notice when it differs from
// what they last heard. The caller holds u.mu.
func (u *updates) tell() {
	v := u.visible()
	if v == u.told {
		return
	}
	u.told = v
	var n *updateNotice
	if v != "" {
		n = &updateNotice{Version: v}
	}
	u.broadcast(map[string]any{"type": "update", "update": n})
	if u.opts.Notice != nil {
		u.opts.Notice(v)
	}
}

// run checks at once and then every Interval, until ctx ends. It returns at
// once when this fh never checks.
func (u *updates) run(ctx context.Context) {
	if u.opts.ReleasesURL == "" || version.ChannelOf(u.current) == version.None {
		return
	}
	// One request a day needs no connection kept open in between, and an
	// idle one would outlive fh's stop.
	client := &http.Client{Transport: &http.Transport{Proxy: http.ProxyFromEnvironment, DisableKeepAlives: true}}
	for {
		tag, err := u.check(ctx, client)
		if err != nil {
			// Quiet on purpose: no network is a normal state, and the next
			// check asks again. What the last good check found stays.
			u.log.Info("update check failed", "url", u.opts.ReleasesURL, "err", err)
		} else {
			u.mu.Lock()
			u.latest = tag
			u.tell()
			u.mu.Unlock()
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(u.opts.Interval):
		}
	}
}

// check asks the Releases server once and returns the newest release this
// fh would update to, "" when it runs the newest.
func (u *updates) check(ctx context.Context, client *http.Client) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, u.opts.Timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.opts.ReleasesURL, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "fh/"+u.current) // GitHub's API refuses a request without one
	resp, err := client.Do(req)
	if err != nil {
		return "", err
	}
	defer func() { _ = resp.Body.Close() }() // the body is read or given up by then
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("the Releases server answered %s", resp.Status)
	}
	var listed []struct {
		TagName    string `json:"tag_name"`
		Prerelease bool   `json:"prerelease"`
		Draft      bool   `json:"draft"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxReleasesBody)).Decode(&listed); err != nil {
		return "", fmt.Errorf("read the list of releases: %w", err)
	}
	releases := make([]version.Release, 0, len(listed))
	for _, r := range listed {
		if !r.Draft { // a draft is not published yet
			releases = append(releases, version.Release{Tag: r.TagName, Prerelease: r.Prerelease})
		}
	}
	tag, _ := version.Newest(u.current, releases)
	return tag, nil
}

// errNotTheNotice refuses a Dismiss or Skip for a release fh shows no
// notice for: a newer release came in since the banner was drawn, or
// another tab already answered.
func errNotTheNotice(tag string) error {
	return fmt.Errorf("fh shows no Update notice for %q", tag)
}

// dismiss hides the notice for tag until the next launch.
func (u *updates) dismiss(tag string) error {
	u.mu.Lock()
	defer u.mu.Unlock()
	if tag == "" || tag != u.visible() {
		return errNotTheNotice(tag)
	}
	u.dismissed = tag
	u.tell()
	return nil
}

// skip hides the notice for tag for good. saved is false when tag is not
// the notice; err is a failed save.
func (u *updates) skip(tag string) (saved bool, err error) {
	u.mu.Lock()
	defer u.mu.Unlock()
	if tag == "" || tag != u.visible() {
		return false, errNotTheNotice(tag)
	}
	if err := u.state.SetSkippedVersion(tag); err != nil {
		return true, fmt.Errorf("save the skipped version: %w", err)
	}
	u.tell()
	return true, nil
}

// registerUpdateRoutes adds the banner's two commands. Both name the
// release the user saw, so a click can't answer a notice that came in
// after the banner was drawn.
func registerUpdateRoutes(srv *server.Server, u *updates) {
	decode := func(w http.ResponseWriter, r *http.Request) (string, bool) {
		var req struct {
			Version string `json:"version"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.Version == "" {
			server.WriteError(w, http.StatusBadRequest, `send {"version": "…"}`)
			return "", false
		}
		return req.Version, true
	}
	srv.Handle("POST /api/update/dismiss", func(w http.ResponseWriter, r *http.Request) {
		tag, ok := decode(w, r)
		if !ok {
			return
		}
		if err := u.dismiss(tag); err != nil {
			server.WriteError(w, http.StatusConflict, err.Error())
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
	srv.Handle("POST /api/update/skip", func(w http.ResponseWriter, r *http.Request) {
		tag, ok := decode(w, r)
		if !ok {
			return
		}
		switch isNotice, err := u.skip(tag); {
		case !isNotice:
			server.WriteError(w, http.StatusConflict, err.Error())
		case err != nil:
			server.WriteError(w, http.StatusInternalServerError, err.Error())
		default:
			w.WriteHeader(http.StatusNoContent)
		}
	})
}
