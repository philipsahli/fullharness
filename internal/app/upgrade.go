package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/philipsahli/fullharness/internal/server"
	"github.com/philipsahli/fullharness/internal/version"
)

// The update button (#391, ADR 0011): fh installs nothing itself, it runs
// `brew upgrade --cask` for the cask of its Release channel and is then
// started again. An update stops every Session, so the user can ask for it
// "when nothing runs": fh then waits until an update cuts no work (see
// holdsUpdate). While brew runs fh takes no new work: no new Session, no new
// message, no Autopilot turn. An fh that Homebrew did not install gets a
// link to the release's DMG instead.

// releaseDownloads is where GitHub serves a release's files, by tag.
const releaseDownloads = "https://github.com/philipsahli/fullharness/releases/download"

// dmgURL is the DMG of the release with that tag. The file's name has the
// version without the v (#393), and GitHub has no fixed link to the newest
// DMG, so the link is built from the tag.
func dmgURL(tag string) string {
	return releaseDownloads + "/" + tag + "/fh_" + strings.TrimPrefix(tag, "v") + ".dmg"
}

// caskOf is the Homebrew cask that installs the Release channel of the fh
// reporting version current: each channel has its own (ADR 0011).
func caskOf(current string) string {
	if version.ChannelOf(current) == version.Beta {
		return "fh@beta"
	}
	return "fh"
}

// The update's status in the notice. "" offers the update.
const (
	updateWaiting   = "waiting"   // "Update when nothing runs": fh updates once nothing holds it back
	updateUpgrading = "upgrading" // brew runs, or fh is about to be started again
	updateFailed    = "failed"    // brew failed; Output says how
	updateNotYet    = "not-yet"   // brew ran and the release is not installed: its tap does not have it yet
	updateUpdated   = "updated"   // the release is installed and nobody starts fh again
)

// errUpdating refuses new work while brew runs: the restart that follows
// would cut it. The UI shows it where it shows any refused command.
var errUpdating = errors.New("fh is updating and restarts in a moment")

// upgrading reports whether brew runs, or fh is about to be started again.
// A failed or cancelled upgrade ends it. It takes a nil receiver, as kick
// does.
func (u *updates) upgrading() bool {
	if u == nil {
		return false
	}
	u.mu.Lock()
	defer u.mu.Unlock()
	return u.status == updateUpgrading
}

// brewListTimeout bounds the question whether Homebrew installed fh. brew
// answers it from its own folders, without the network.
const brewListTimeout = 30 * time.Second

// brewStopDelay is how long a brew that fh interrupted at its own stop gets
// to clean up before it is killed.
const brewStopDelay = 10 * time.Second

// maxBrewOutput is how much of brew's output fh keeps: the end, where the
// error is.
const maxBrewOutput = 16 << 10

// upgradeCommand is what the update button runs, as the user would type it.
func (u *updates) upgradeCommand() string {
	return "brew upgrade --cask " + caskOf(u.current)
}

// brewCommand is brew with args, run in fh's folder: the folder fh was
// started in may be gone by now.
func (u *updates) brewCommand(ctx context.Context, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, "brew", args...)
	cmd.Dir = u.dir
	return cmd
}

// installedByBrew reports whether Homebrew installed this fh's cask, which
// is when `brew upgrade --cask` can update it. No brew on PATH, a brew that
// does not know the cask and a brew that does not answer all mean no.
func (u *updates) installedByBrew(ctx context.Context) bool {
	if _, err := exec.LookPath("brew"); err != nil {
		return false
	}
	ctx, cancel := context.WithTimeout(ctx, brewListTimeout)
	defer cancel()
	return u.brewCommand(ctx, "list", "--cask", caskOf(u.current)).Run() == nil
}

// start is the update button. With wait it waits until nothing runs; else
// brew runs now.
func (u *updates) start(tag string, wait bool) error {
	u.mu.Lock()
	defer u.mu.Unlock()
	switch {
	case tag == "" || tag != u.visible():
		return errNotTheNotice(tag)
	case u.status == updateUpgrading:
		return errUpgrading
	case !u.brew:
		return errors.New("this fh was not installed by Homebrew; download the DMG")
	}
	if !wait {
		u.begin()
		return nil
	}
	u.status, u.output = updateWaiting, ""
	u.tell()
	// waitIdle decides, also when nothing runs right now: asking here and
	// then waiting could miss the Session that ends in between.
	u.kick()
	return nil
}

// cancel ends the wait of "Update when nothing runs".
func (u *updates) cancel(tag string) error {
	u.mu.Lock()
	defer u.mu.Unlock()
	switch {
	case tag == "" || tag != u.visible():
		return errNotTheNotice(tag)
	case u.status == updateUpgrading:
		return errUpgrading
	case u.status != updateWaiting:
		return errors.New("fh is not waiting to update")
	}
	u.status = ""
	u.tell()
	return nil
}

// errUpgrading refuses whatever would change the notice while brew runs: an
// upgrade that has started can't be taken back.
var errUpgrading = errors.New("fh is updating")

// kick makes waitIdle look again. Whatever can end a Session's work or an
// Autopilot turn calls it; it never blocks, so it is safe under any lock.
// The Sessions exist before the updates do (app.go), so it takes a nil
// receiver: nothing waits yet.
func (u *updates) kick() {
	if u == nil {
		return
	}
	select {
	case u.kicks <- struct{}{}:
	default: // a look is already due
	}
}

// waitIdle starts the update that waits once nothing holds it back
// (holdsUpdate in running.go). It returns when ctx ends.
func (u *updates) waitIdle(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			return
		case <-u.kicks:
		}
		u.mu.Lock()
		waiting := u.status == updateWaiting
		u.mu.Unlock()
		// holds reads the Sessions under their own lock, so u.mu is not
		// held across it.
		if !waiting || u.holds() {
			continue
		}
		u.mu.Lock()
		// Not cancelled in between, and the notice is still there: a
		// release taken back leaves nothing to update to.
		if u.status == updateWaiting && u.visible() != "" {
			u.begin()
		}
		u.mu.Unlock()
	}
}

// begin runs the upgrade to the release of the notice in the background.
// The caller holds u.mu.
func (u *updates) begin() {
	tag := u.visible()
	u.status, u.output = updateUpgrading, ""
	u.tell()
	u.background(func(ctx context.Context) { u.upgrade(ctx, tag) })
}

// installed reports whether Homebrew has the release with that tag
// installed now. brew answers from its own folders, without the network:
// `brew list --cask --versions fh` prints "fh 0.4.0".
func (u *updates) installed(ctx context.Context, tag string) (bool, error) {
	ctx, cancel := context.WithTimeout(ctx, brewListTimeout)
	defer cancel()
	out, err := u.brewCommand(ctx, "list", "--cask", "--versions", caskOf(u.current)).CombinedOutput()
	if err != nil {
		return false, fmt.Errorf("brew list --cask --versions %s: %w: %s", caskOf(u.current), err, strings.TrimSpace(string(out)))
	}
	fields := strings.Fields(string(out))
	return len(fields) > 1 && slices.Contains(fields[1:], strings.TrimPrefix(tag, "v")), nil
}

// upgrade runs brew and then has fh started again as the release with that
// tag, or says why not.
func (u *updates) upgrade(ctx context.Context, tag string) {
	cmd := u.brewCommand(ctx, "upgrade", "--cask", caskOf(u.current))
	// Homebrew fetches its taps at most once a day before an upgrade, so a
	// release that came out since then is not there yet, and brew would
	// answer that fh is up to date. A short limit makes it fetch first. The
	// user's own setting wins.
	if _, set := os.LookupEnv("HOMEBREW_AUTO_UPDATE_SECS"); !set {
		cmd.Env = append(os.Environ(), "HOMEBREW_AUTO_UPDATE_SECS=60")
	}
	out := &tail{max: maxBrewOutput}
	cmd.Stdout, cmd.Stderr = out, out
	// When fh stops while brew runs, brew gets Ctrl+C, which it answers by
	// cleaning up, and only then a kill.
	cmd.Cancel = func() error { return cmd.Process.Signal(os.Interrupt) }
	cmd.WaitDelay = brewStopDelay //nolint:forbidigo // #613: also the time from Ctrl+C to the kill
	u.log.Info("update: running brew", "command", u.upgradeCommand())
	err := cmd.Run()
	// brew exits 0 too when it had nothing to upgrade to, so fh reads
	// what is installed before it starts again: an fh that came back as
	// the old release would offer the same update at once.
	has := false
	if err == nil && ctx.Err() == nil {
		if has, err = u.installed(ctx, tag); err != nil {
			_, _ = out.Write([]byte("\n" + err.Error())) // a tail's Write never fails
		}
	}

	u.mu.Lock()
	defer u.mu.Unlock()
	if ctx.Err() != nil {
		return // fh is stopping; nobody is left to tell
	}
	if err != nil {
		u.log.Error("update: brew failed", "command", u.upgradeCommand(), "err", err)
		u.status, u.output = updateFailed, strings.TrimSpace(out.String())
		if u.output == "" {
			u.output = err.Error() // brew did not start, or printed nothing
		}
		u.tell()
		return
	}
	if !has {
		// Homebrew's tap gets the release some time after GitHub has it.
		u.log.Error("update: brew ran and the release is not installed", "command", u.upgradeCommand(), "release", tag)
		u.status, u.output = updateNotYet, strings.TrimSpace(out.String())
		u.tell()
		return
	}
	u.log.Info("update: brew upgraded fh", "command", u.upgradeCommand(), "release", tag)
	if u.opts.Restart != nil {
		// The notice stays at upgrading until this fh is gone.
		u.opts.Restart()
		return
	}
	u.status = updateUpdated
	u.tell()
}

// tail keeps the last max bytes written to it. brew's two output streams
// write to one tail, which os/exec does from one goroutine; the lock is for
// the reader.
type tail struct {
	max int
	mu  sync.Mutex
	buf []byte
}

func (t *tail) Write(p []byte) (int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.buf = append(t.buf, p...)
	if over := len(t.buf) - t.max; over > 0 {
		t.buf = t.buf[over:]
	}
	return len(p), nil
}

func (t *tail) String() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return string(t.buf)
}

// registerUpgradeRoutes adds the update button's two commands. Like Dismiss
// and Skip, both name the release the user saw.
func registerUpgradeRoutes(srv *server.Server, u *updates) {
	srv.Handle("POST /api/update/start", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Version string `json:"version"`
			When    string `json:"when"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil || (req.When != "now" && req.When != "nothing-runs") {
			server.WriteError(w, http.StatusBadRequest, `send {"version": "…", "when": "now" or "nothing-runs"}`)
			return
		}
		if err := u.start(req.Version, req.When == "nothing-runs"); err != nil {
			server.WriteError(w, http.StatusConflict, err.Error())
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
	srv.Handle("POST /api/update/cancel", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Version string `json:"version"`
		}
		// A body that is no JSON names no version, which cancel refuses.
		_ = json.NewDecoder(r.Body).Decode(&req)
		if err := u.cancel(req.Version); err != nil {
			server.WriteError(w, http.StatusConflict, err.Error())
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
}
