// Package app wires one fh launch: it picks the port, generates the token,
// starts the server and opens the browser, or, when an fh instance already
// runs for the same folder, opens a tab on that one instead.
package app

import (
	"cmp"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"sync"
	"time"

	"github.com/philipsahli/fullharness/internal/agent"
	"github.com/philipsahli/fullharness/internal/autopilot"
	"github.com/philipsahli/fullharness/internal/autopilot/status"
	"github.com/philipsahli/fullharness/internal/classify"
	"github.com/philipsahli/fullharness/internal/project"
	"github.com/philipsahli/fullharness/internal/server"
	"github.com/philipsahli/fullharness/internal/session"
	"github.com/philipsahli/fullharness/internal/starter"
	"github.com/philipsahli/fullharness/internal/state"
	"github.com/philipsahli/fullharness/internal/tracker"
	"github.com/philipsahli/fullharness/internal/version"
	"github.com/philipsahli/fullharness/web"
)

// DefaultPort is the port fh listens on unless configured otherwise.
const DefaultPort = 4815

// Options configure one launch.
type Options struct {
	// Dir holds config.toml and the runtime state files.
	Dir string
	// LogDir holds fh.log and the Session logs: the OS's log folder
	// (DefaultLogDir) when cmd/fh got no --dir. "" means Dir, so make dev
	// and the tests keep their logs with their state (#481).
	LogDir string
	// Port overrides config.toml's port. nil means config.toml, else
	// DefaultPort; 0 picks a free port.
	Port *int
	// Version is what this build was stamped with: a release's tag without
	// its v (0.3.0), a git describe of a source build, or "" when nothing
	// stamped it, which fh reports as "dev". fh reads its Release channel
	// from it (ADR 0011).
	Version string
	// Build says which fh this is, for the "fh started" log line: "app" for
	// the macOS app build, else "cli", which "" also means.
	Build string
	// OpenBrowser opens a URL in the user's browser.
	OpenBrowser func(url string)
	// Osascript replaces the osascript call that shows a native
	// notification when no tab can show it: it gets osascript's arguments
	// at the moment fh decides to notify, and no program runs. nil runs the
	// osascript on PATH and kills it after osascriptLimit, a limit a loaded
	// machine can delay a program past (#269).
	Osascript func(args ...string) error
	// OpenExternal opens a URL with the system: a web link in the default
	// browser, a vscode://file/ link in VS Code. fh's own window (the macOS
	// app) asks for it through POST /api/open-external, because a webview
	// follows no link that asks for a new tab. nil leaves that route out.
	OpenExternal func(url string) error
	// Notify shows a Notification. The macOS app sets it and shows every
	// Notification itself, under fh's name, where a click can open the
	// Session. nil keeps the tabs first and osascript after them.
	Notify func(Notification) error
	// Quit quits fh once the user confirmed the Quit warning (#386). Only
	// the macOS app sets it: POST /api/quit calls it, and it must return
	// without waiting for fh to stop. nil leaves that route out; fh started
	// from a terminal stops on Ctrl+C.
	Quit func()
	// ShowWindow brings fh's own window to the front (the macOS app). The fh
	// command asks for it through POST /api/show-window when this fh already
	// runs (ShowRunningWindow). nil leaves that route out: this fh has no
	// window.
	ShowWindow func()
	// Update configures the Update notice (update.go). The zero value never
	// asks a Releases server.
	Update UpdateOptions
	// Dev keeps the token of the previous launch in Dir across restarts, so
	// an open tab stays authorised and only reloads (make dev). The token
	// still lives only in the 0600 launch file. cmd/fh allows it only with an
	// explicit --dir, never for the real config folder.
	Dev bool
	// Stderr receives fh's log lines next to fh.log; nil discards them.
	Stderr io.Writer
	// Verbose logs at debug level.
	Verbose bool
	// PreviousCrash is the file that holds the stack of the run before this
	// one, if that run crashed (KeepCrashes returns it). fh logs it once.
	PreviousCrash string
	// AgentStartTimeout bounds an Agent's start-up (initialize and
	// session/new); zero means DefaultAgentStartTimeout.
	AgentStartTimeout time.Duration
	// RefreshInterval is how often Worktree state is re-read while a tab is
	// connected; zero means DefaultRefreshInterval.
	RefreshInterval time.Duration
	// AutopilotInterval is how often Autopilot looks at the tracker; zero
	// means DefaultAutopilotInterval.
	AutopilotInterval time.Duration
	// BeforeWorktreeRemove runs right before git removes a Worktree, while
	// the removal is reserved; tests use it to hold a removal open. nil
	// means nothing runs.
	BeforeWorktreeRemove func()
	// NoFetch: fh never runs `git fetch`. The Go tests set it unless they
	// test the fetch, so none reaches GitHub, and a Project's fetch changes
	// nothing a test counts.
	NoFetch bool
	// FetchTicks replaces the timer that runs `git fetch` in each Project
	// every FetchInterval; tests send on it instead of waiting 5 minutes.
	// nil means the timer.
	FetchTicks <-chan time.Time
	// BeforeFetch runs right before git fetches a Project, in the fetch's
	// own goroutine; tests use it to count fetches and to hold one open.
	// nil means nothing runs.
	BeforeFetch func(repo string)
	// Now is the clock that ages a Project's cached gh read (ADR 0015);
	// tests set it to make a read 60 s or 6 min old without waiting. nil
	// means time.Now.
	Now func() time.Time
}

// DefaultAgentStartTimeout leaves room for npx to download the Claude Code
// adapter on its first start.
const DefaultAgentStartTimeout = 2 * time.Minute

// DefaultRefreshInterval keeps Worktree state about as fresh as a glance
// needs, at a few git calls per Worktree per tick (#3).
const DefaultRefreshInterval = 10 * time.Second

// FetchInterval is how often fh runs `git fetch` in each GitHub Project. A
// constant, not a setting (Spec #313): often enough that a PR merged on
// GitHub reads merged soon, rare enough that a dozen Projects cost little.
const FetchInterval = 5 * time.Minute

// DefaultAutopilotInterval is how often Autopilot looks for new work in the
// tracker, next to looking whenever a turn of its own ends.
const DefaultAutopilotInterval = time.Minute

// Instance is the result of a launch. If another fh was already running, the
// Instance only opened a tab on it: Wait returns at once and Close does nothing.
type Instance struct {
	dir   string
	token string
	// reader is the read-only credential of fh status (ADR 0031); Close
	// removes its file, also in Dev mode.
	reader string
	dev    bool           // keep the launch file on Close, for the next launch's token
	srv    *server.Server // nil when the launch handed off to a running instance

	sessions *session.Manager
	projects *project.Registry // waited on at Close for its PR fetches
	logFile  io.Closer
	log      *slog.Logger
	running  func() Running    // what a quit would stop (running.go)
	pilot    *autopilot.Runner // for the tests' Look (export_test.go)

	done      chan struct{}
	stop      chan struct{} // ends the refresh loop
	serveErr  error
	closeOnce sync.Once

	// Autopilot's work runs in goroutines started by goBackground. Close
	// cancels bgCtx and waits for them, so nothing writes to dir after
	// Close returns (#68).
	bgCtx    context.Context
	bgCancel context.CancelFunc
	bgMu     sync.Mutex
	bgClosed bool // set by Close: goBackground starts nothing more
	bg       sync.WaitGroup
}

// goBackground runs f in its own goroutine with a context that Close
// cancels, unless Close has started.
func (i *Instance) goBackground(f func(ctx context.Context)) {
	i.bgMu.Lock()
	defer i.bgMu.Unlock()
	if i.bgClosed {
		return
	}
	i.bg.Go(func() { f(i.bgCtx) })
}

// Start launches fh and opens the browser on an authorised URL.
func Start(ctx context.Context, opts Options) (*Instance, error) {
	if err := os.MkdirAll(opts.Dir, 0o700); err != nil {
		return nil, err
	}
	cfg, err := loadConfig(opts.Dir)
	if err != nil {
		return nil, err
	}
	port := DefaultPort
	switch {
	case opts.Port != nil:
		port = *opts.Port
	case cfg.Port != nil:
		port = *cfg.Port
	}

	if li, ok := readLaunchFile(opts.Dir); ok && li.Answers() {
		return handOff(li, opts), nil
	}

	token, err := launchToken(opts)
	if err != nil {
		return nil, err
	}
	ln, err := net.Listen("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(port)))
	if err != nil {
		// Another fh launched at the same moment may hold the port without
		// having written its launch file yet.
		if li, ok := waitForRunning(opts.Dir, handOffWait); ok {
			return handOff(li, opts), nil
		}
		return nil, fmt.Errorf("listen on 127.0.0.1:%d (set another port with --port or in config.toml): %w", port, err)
	}
	port = ln.Addr().(*net.TCPAddr).Port
	if err := writeLaunchFile(opts.Dir, Launch{PID: os.Getpid(), Port: port, Token: token}); err != nil {
		_ = ln.Close() // the launch file error is the one worth reporting
		return nil, fmt.Errorf("write launch file: %w", err)
	}

	inst := &Instance{dir: opts.Dir, token: token, dev: opts.Dev, done: make(chan struct{})}
	inst.bgCtx, inst.bgCancel = context.WithCancel(context.Background())
	fail := func(err error) (*Instance, error) {
		_ = ln.Close()                        // the original error is the one worth reporting
		_ = removeLaunchFile(opts.Dir, token) // as above
		return nil, err
	}
	stderr := opts.Stderr
	if stderr == nil {
		stderr = io.Discard
	}
	logs := cmp.Or(opts.LogDir, opts.Dir)
	if err := os.MkdirAll(filepath.Join(logs, sessionLogs), 0o700); err != nil {
		return fail(err)
	}
	log, logFile, err := newLogger(logs, stderr, opts.Verbose)
	if err != nil {
		return fail(fmt.Errorf("open fh.log: %w", err))
	}
	inst.logFile = logFile
	inst.log = log
	if opts.PreviousCrash != "" {
		log.Error("previous run crashed", "file", opts.PreviousCrash)
	}
	st, err := state.Open(opts.Dir)
	if err != nil {
		return fail(err)
	}
	waits, err := newWaitStarts(st.Waits, st.SetWaits, log)
	if err != nil {
		return fail(fmt.Errorf("read wait starts from state.json: %w", err))
	}
	var srv *server.Server
	statuses := newAutopilotStatuses()
	prInbox := newPRItems()
	// sessions doesn't exist yet when Open reads the Projects; a Relabel
	// once sessions are restored fills in the Session rule.
	var sessions *session.Manager
	linked := func(path string) (bool, error) {
		if sessions == nil {
			return false, nil
		}
		return sessions.Linked(path)
	}
	reg, err := project.Open(opts.Dir, st.CreatedWorktree, linked, func(ps []project.Project) {
		srv.Broadcast(map[string]any{"type": "projects", "projects": ps})
		statuses.Kick() // the Autopilot switch, or a Project added or removed
	})
	if err != nil {
		return fail(err)
	}
	inst.projects = reg
	var upd *updates            // set before fh serves; no Session changes state before that
	var notes *notifier         // set once srv exists; nothing enters Waiting before that
	var pilot *autopilot.Runner // set once srv exists; no turn ends before that
	startTimeout := opts.AgentStartTimeout
	if startTimeout == 0 {
		startTimeout = DefaultAgentStartTimeout
	}
	sessions = session.New(session.Config{
		StartTimeout: startTimeout,
		LogDir:       filepath.Join(logs, sessionLogs),
		Broadcast: func(ev any) {
			srv.Broadcast(ev)
			// A Session that starts, ends a turn, exits or closes can
			// change its Feature's Autopilot status.
			if m, ok := ev.(map[string]any); ok && (m["type"] == "session" || m["type"] == "closed") {
				statuses.Kick()
				upd.kick() // "Update when nothing runs" may have waited for this Session
				// A turn that ran in it is over without a TurnEnded, so
				// Autopilot may start another one now (#354). In a
				// goroutine: that start broadcasts too.
				id, over := m["session"].(string) // of a "closed" event
				if sum, ok := m["session"].(session.Summary); ok {
					id, over = sum.ID, sum.Autopilot && sum.State == session.Exited
				}
				if over {
					inst.goBackground(func(ctx context.Context) { pilot.TurnFreed(ctx, id) })
				}
			}
		},
		// While the Session still shows the turn as Working: a look that
		// read it idle before this mark would act on the verdict of the
		// turn before (#654).
		TurnEnding: func(id string) { pilot.TurnEnding(id) },
		// A turn usually changes files; show it without waiting for a tick.
		TurnEnded: func(e session.TurnEnd) {
			reg.Refresh()
			// pilot is set before fh serves, so before any turn can end.
			// The time is taken here, in turn order; the classifier runs
			// in its own goroutine.
			at := time.Now()
			inst.goBackground(func(ctx context.Context) { pilot.TurnEnded(ctx, e, at) })
		},
		Persist: func(saved []session.Saved) {
			if err := st.SetSessions(saved); err != nil {
				log.Error("save sessions failed", "err", err)
			}
		},
		Commands: func(agentID string, names []string) {
			if err := st.SetCommands(agentID, names); err != nil {
				log.Error("save agent commands failed", "agent", agentID, "err", err)
			}
		},
		EnteredWaiting: func(sum session.Summary, what string, viewed bool) {
			notes.enteredWaiting(sum, what, viewed)
		},
		Changed: reg.Relabel,
		Worktree: func(project, cwd string) string {
			return worktreeHolding(reg, project, cwd)
		},
		Adopted: func(wt string) {
			if err := st.AddWorktree(wt); err != nil {
				log.Error("save adopted worktree failed", "worktree", wt, "err", err)
			}
			reg.Refresh() // the Worktree is no Agent worktree any more
		},
		Log: log,
	})
	inst.sessions = sessions
	agents := agent.Resolve(cfg.Agents)
	var saved []session.Saved
	if err := st.Sessions(&saved); err != nil {
		return fail(fmt.Errorf("read sessions from state.json: %w", err))
	}
	sessions.Restore(saved, func(id string) (agent.Definition, bool) {
		i := slices.IndexFunc(agents, func(a agent.Definition) bool { return a.ID == id })
		if i < 0 {
			return agent.Definition{}, false
		}
		return agents[i], true
	})
	sessions.SweepLogs()
	ver := cmp.Or(opts.Version, "dev")
	channel := version.ChannelOf(ver)
	upd = newUpdates(opts.Update, cfg.UpdateCheck == nil || *cfg.UpdateCheck, ver, st, log, func(ev any) { srv.Broadcast(ev) },
		upgrader{dir: opts.Dir, holds: func() bool { return holdsUpdate(sessions, statuses) }, background: inst.goBackground, changed: statuses.Kick})
	srv = server.New(ln, token, web.Dist(), func() map[string]any {
		// dev tells the tab to reload on a restart instead of stopping.
		// channel is the Release channel, "" for a source build.
		return map[string]any{"projects": reg.List(), "sessions": sessions.List(), "inbox": sessions.Inbox(), "autopilot": statuses.List(), "reasonNames": status.Names(), "prItems": prInbox.List(), "prFixing": prInbox.Fixing(), "dev": opts.Dev, "version": ver, "channel": channel, "update": upd.notice()}
	}, log)
	reg.Relabel() // broadcasts, so only once srv exists
	notes = newNotifier(srv, log, opts.Notify, opts.Osascript)
	registerProjectRoutes(srv, reg, cfg.ScanFolder)
	if opts.OpenExternal != nil {
		registerExternalRoute(srv, opts.OpenExternal)
	}
	if opts.ShowWindow != nil {
		registerWindowRoute(srv, opts.ShowWindow)
	}
	registerUpdateRoutes(srv, upd)
	registerUpgradeRoutes(srv, upd)
	now := opts.Now
	if now == nil {
		now = time.Now
	}
	boards := &boards{cache: map[string]*ghEntry{}, now: now, background: inst.goBackground, ctx: inst.bgCtx, failed: readFailures[string]{log: log}}
	reg.ReadPRs(boards.prs)
	registerBoardRoutes(srv, reg, boards, sessions, statuses.Kick)
	// pilot is set before fh serves, so before any request can come.
	registerTrackerWrites(srv, reg, boards, statuses.Kick, func(project, feature string) { pilot.LeftNow(project, feature) })
	registerRoadmapRoutes(srv, reg, boards, sessions)
	registerSwitcherRoutes(srv, reg, boards)
	remover := worktreeRemover{sessions: sessions, state: st, log: log, beforeRemove: opts.BeforeWorktreeRemove}
	registerWorktreeRoutes(srv, worktreeDeps{projects: reg, sessions: sessions, remover: remover, log: log, fetch: !opts.NoFetch})
	classifier, err := classify.New(cfg.Classifier.provider(), opts.Dir, log)
	if err != nil {
		return fail(err)
	}
	registerClassifierRoutes(srv, classifier)
	start := &starter.Starter{Projects: reg, Sessions: sessions, State: st, Agents: agents, Specs: boards.specs, Purpose: boards.startPurpose, Log: log}
	deps := sessionDeps{
		projects: reg,
		sessions: sessions,
		state:    st,
		start:    start,
		updating: upd.upgrading,
		purposes: &purposes{classifier: purposeClassifier(cfg, classifier), sessions: sessions, background: inst.goBackground, log: log},
		scopes: &scopes{checker: scopeChecker(cfg, classifier), sessions: sessions, start: start,
			classifier: purposeClassifier(cfg, classifier), background: inst.goBackground, log: log,
			board: func(repo string) (tracker.Board, bool) { return boards.read(repo, false) }},
		boards: boards,
		log:    log,
	}
	registerSessionRoutes(srv, deps)
	changes := newPRChanges(log)
	// Autopilot's Update branch is the merger's, which needs pilot: merges
	// is set below, before Autopilot's first look.
	//
	// The three Autopilot functions below read PRs from the board's cache,
	// so fh's stop cancels their gh calls, as it does the board's (#282).
	// A cancelled branch update is tried again on Autopilot's next look.
	var merges merger
	autopilotUpdate := func(project, feature, ticket string, pr int) (bool, error) {
		return merges.updateOwn(inst.bgCtx, sessions.List(), project, feature, ticket, pr)
	}
	autopilotConflict := func(project, feature, ticket string, pr int) (autopilot.ConflictState, error) {
		return merges.conflictOwn(inst.bgCtx, sessions.List(), project, feature, ticket, pr)
	}
	autopilotFix := func(project, _, _ string, pr int) (string, error) {
		return merges.fixOwn(inst.bgCtx, project, pr)
	}
	if pilot, err = newAutopilot(deps, boards, changes, classifier, cfg.Autopilot.maxTurns(), statuses.Kick, autopilotUpdate, autopilotConflict, autopilotFix); err != nil {
		return fail(fmt.Errorf("read autopilot from state.json: %w", err))
	}
	inst.pilot = pilot
	registerAutopilotRoutes(srv, reg, agents, pilot, inst.goBackground)
	registerAutopilotHistoryRoute(srv, pilot)
	registerUIPathsRoute(srv, reg)
	registerScreenshotReviewRoutes(srv, reg, boards, changes, sessions, pilot, inst.goBackground)
	registerRequestChangesRoute(srv, reg, boards, sessions, pilot, inst.goBackground)
	registerStopPointRoutes(srv, reg, boards, sessions, pilot, inst.goBackground)
	merges = merger{reg: reg, boards: boards, changes: changes, pilot: pilot, background: inst.goBackground, changed: statuses.Kick,
		sessions: deps, fixes: newConflictFixes(), waits: waits}
	registerMergeRoutes(srv, merges)
	registerFixRoute(srv, merges)
	registerResumeRoute(srv, merges)
	registerDiscardRoute(srv, merges, remover)
	specs := specWriter{reg: reg, boards: boards, sessions: sessions, pilot: pilot, background: inst.goBackground, changed: statuses.Kick,
		closed: func(project, feature string) {
			if left, changed := prInbox.dropCloseSpec(project, feature); changed {
				srv.Broadcast(map[string]any{"type": "prItems", "items": left})
			}
		}}
	registerSpecRoutes(srv, specs)
	registerTicketRoutes(srv, specs)
	registerAutopilotFlowRoute(srv, reg, boards, sessions, pilot, statuses)
	titles := &featureTitles{}
	inst.running = func() Running { return runningNow(reg, sessions, statuses, titles) }
	registerRunningRoute(srv, inst.running)
	inst.reader, err = registerStatusRoute(srv, opts.Dir, port, func() StatusReport { return statusReport(reg, sessions, statuses, titles) })
	if err != nil {
		return fail(err)
	}
	if opts.Quit != nil {
		registerQuitRoute(srv, opts.Quit, log)
	}
	log.Info("fh started", "version", ver, "commit", commit(), "os", runtime.GOOS, "arch", runtime.GOARCH,
		"build", cmp.Or(opts.Build, "cli"), "port", port, "dir", opts.Dir, "logs", logs, "dev", opts.Dev)
	// Nothing refreshes while no tab is open, so a tab that connects after a
	// quiet spell gets the last state read, then the current one at once.
	srv.OnConnect(reg.Refresh)
	inst.srv = srv
	inst.stop = make(chan struct{})
	interval := opts.RefreshInterval
	if interval == 0 {
		interval = DefaultRefreshInterval
	}
	go refreshLoop(reg, srv, interval, inst.stop)
	reg.BeforeFetch(opts.BeforeFetch)
	if !opts.NoFetch {
		inst.goBackground(func(ctx context.Context) { fetchLoop(ctx, reg, opts.FetchTicks) })
	}
	pilotInterval := opts.AutopilotInterval
	if pilotInterval == 0 {
		pilotInterval = DefaultAutopilotInterval
	}
	inst.goBackground(func(ctx context.Context) { pilot.Run(ctx, pilotInterval) })
	statusLog := newStatusLog(log)
	inst.goBackground(func(ctx context.Context) {
		statuses.run(ctx, pilotInterval, func(prev []status.Status) []status.Status {
			return computeAutopilotStatuses(reg, boards, sessions, pilot, titles, upd.upgrading(), prev, statusLog, waits)
		}, func(ev any) {
			srv.Broadcast(ev)
			upd.kick() // "Update when nothing runs" may have waited for this Autopilot turn
		}, func(ctx context.Context) {
			if next, fixing := merges.items(ctx, sessions.List(), prInbox.List(), prInbox.Fixing()); prInbox.set(next, fixing) {
				srv.Broadcast(map[string]any{"type": "prItems", "items": next, "fixing": fixing})
			}
		})
	})
	statuses.Kick()
	inst.goBackground(upd.run) // in the background: the start never waits for the Releases server
	inst.goBackground(upd.waitIdle)
	go func() {
		inst.serveErr = inst.srv.Serve()
		close(inst.done)
	}()
	opts.OpenBrowser(authURL(port, token))
	return inst, nil
}

// handOffWait is how long a launch that lost the port waits for the winner's
// launch file. The winner writes it right after binding, so this is generous.
const handOffWait = 2 * time.Second

// handOff opens a tab on the running instance li instead of starting a server.
func handOff(li Launch, opts Options) *Instance {
	opts.OpenBrowser(authURL(li.Port, li.Token))
	done := make(chan struct{})
	close(done)
	return &Instance{done: done}
}

func waitForRunning(dir string, d time.Duration) (Launch, bool) {
	deadline := time.Now().Add(d)
	for {
		if li, ok := readLaunchFile(dir); ok && li.Answers() {
			return li, true
		}
		if time.Now().After(deadline) {
			return Launch{}, false
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// refreshLoop re-reads Worktree state every interval while a tab is
// connected; with no tab open nobody would see the result. A tab that
// connects gets the last state read, and the next tick updates it.
func refreshLoop(reg *project.Registry, srv *server.Server, interval time.Duration, stop <-chan struct{}) {
	t := time.NewTicker(interval)
	defer t.Stop()
	for {
		select {
		case <-stop:
			return
		case <-t.C:
			if srv.Tabs() > 0 {
				reg.Refresh()
			}
		}
	}
}

// fetchLoop fetches every Project once at start and then on each tick,
// whether a tab is open or not: Autopilot reads branches without one.
// ticks nil means a FetchInterval timer.
func fetchLoop(ctx context.Context, reg *project.Registry, ticks <-chan time.Time) {
	if ticks == nil {
		t := time.NewTicker(FetchInterval)
		defer t.Stop()
		ticks = t.C
	}
	reg.FetchAll()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticks:
			reg.FetchAll()
		}
	}
}

// Wait blocks until the server stops.
func (i *Instance) Wait() error {
	<-i.done
	if i.serveErr == nil || errors.Is(i.serveErr, http.ErrServerClosed) {
		return nil
	}
	return i.serveErr
}

// Close stops the server and removes the launch file.
func (i *Instance) Close() error {
	if i.srv == nil {
		return nil
	}
	var err error
	i.closeOnce.Do(func() {
		close(i.stop)
		i.bgMu.Lock()
		i.bgClosed = true
		i.bgMu.Unlock()
		i.bgCancel()
		// Agent processes end with fh (ADR 0002).
		i.sessions.StopAll()
		err = i.srv.Close()
		// Cancels running PR fetches and waits for them, so none outlives fh.
		i.projects.Close()
		i.bg.Wait()
		defer func() { _ = i.logFile.Close() }() // nothing left to log the error to
		if rmErr := removeReaderFile(i.dir, i.reader); err == nil {
			err = rmErr
		}
		if i.dev {
			return // the next dev launch reuses the token from this file
		}
		if rmErr := removeLaunchFile(i.dir, i.token); err == nil {
			err = rmErr
		}
	})
	return err
}

// launchToken returns the token for this launch: new each time, except in
// Dev mode, where the previous (no longer running) launch's token is kept.
func launchToken(opts Options) (string, error) {
	if opts.Dev {
		if li, ok := readLaunchFile(opts.Dir); ok {
			return li.Token, nil
		}
	}
	return newToken()
}

func newToken() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}
