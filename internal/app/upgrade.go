package app

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"os/exec"
	"strings"
	"sync"
	"time"

	"github.com/philipsahli/fullharness/internal/server"
	"github.com/philipsahli/fullharness/internal/version"
)

// The update button (#391, ADR 0011): fh installs nothing itself, it runs
// `brew upgrade --cask` for the cask of its Release channel and is then
// started again. An update stops every Session, so the user can ask for it
// "when idle": fh then waits until nothing runs. An fh that Homebrew did not
// install gets a link to the release's DMG instead.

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
	updateWaiting   = "waiting"   // "Update when idle": fh updates once nothing runs
	updateUpgrading = "upgrading" // brew runs, or fh is about to be started again
	updateFailed    = "failed"    // brew failed; Output says how
	updateUpdated   = "updated"   // the release is installed and nobody starts fh again
)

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

// start is the update button. With idle it waits until nothing runs; else
// brew runs now.
func (u *updates) start(tag string, idle bool) error {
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
	if !idle {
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

// cancel ends the wait of "Update when idle".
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

// waitIdle starts the update that waits for idle once nothing runs: no
// Session is Starting, Working or Waiting and no Autopilot turn runs, the
// same list the dialog showed (running.go). It returns when ctx ends.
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
		// running reads the Sessions under their own lock, so u.mu is not
		// held across it.
		if !waiting || u.running().Any() {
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

// begin runs the upgrade in the background. The caller holds u.mu.
func (u *updates) begin() {
	u.status, u.output = updateUpgrading, ""
	u.tell()
	u.background(u.upgrade)
}

// upgrade runs brew and then has fh started again, or says why brew failed.
func (u *updates) upgrade(ctx context.Context) {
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
	cmd.WaitDelay = brewStopDelay
	u.log.Info("update: running brew", "command", u.upgradeCommand())
	err := cmd.Run()

	u.mu.Lock()
	defer u.mu.Unlock()
	if ctx.Err() != nil {
		return // fh is stopping; nobody is left to tell
	}
	if err != nil {
		u.log.Info("update: brew failed", "command", u.upgradeCommand(), "err", err)
		u.status, u.output = updateFailed, strings.TrimSpace(out.String())
		if u.output == "" {
			u.output = err.Error() // brew did not start, or printed nothing
		}
		u.tell()
		return
	}
	u.log.Info("update: brew upgraded fh", "command", u.upgradeCommand())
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
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil || (req.When != "now" && req.When != "idle") {
			server.WriteError(w, http.StatusBadRequest, `send {"version": "…", "when": "now" or "idle"}`)
			return
		}
		if err := u.start(req.Version, req.When == "idle"); err != nil {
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
