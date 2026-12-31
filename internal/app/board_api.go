package app

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"sync"
	"time"

	"github.com/philipsahli/fullharness/internal/gitremote"
	"github.com/philipsahli/fullharness/internal/project"
	"github.com/philipsahli/fullharness/internal/server"
	"github.com/philipsahli/fullharness/internal/session"
	"github.com/philipsahli/fullharness/internal/tracker"
	"github.com/philipsahli/fullharness/internal/worktree"
)

// ghCacheFor is how long a Project's gh results are reused. The board view
// reads every 60 s; several tabs on one board share one gh call within
// this window, and Refresh skips it.
const ghCacheFor = 50 * time.Second

// ghStaleFor is how old a Project's gh read may be and still be sent to
// the board and the Roadmap at once: past ghCacheFor their request gets it
// without waiting while one background read replaces it (ADR 0015). An
// older read, such as the one left when the laptop slept, could show
// Tickets that moved long ago, so the request waits for a new one.
const ghStaleFor = 5 * time.Minute

// ghWant is which gh read a caller takes.
type ghWant int

const (
	// ghCurrent is a read younger than ghCacheFor, or else a new one the
	// caller waits for. Readers that act on what they read take it: a
	// merge, a Stop point, Autopilot.
	ghCurrent ghWant = iota
	// ghLastRead also takes a read younger than ghStaleFor at once. Only
	// the screens that show a board take it: they show it and update.
	ghLastRead
	// ghNew is always a new read: Refresh.
	ghNew
	// ghKept is the last read, however old, and never a new one: for a
	// reader that runs right after another one read (the Inbox's PR items
	// after the Autopilot statuses), so it adds no gh call of its own.
	ghKept
)

// errNoGhRead: ghKept found no read that has what was asked for.
var errNoGhRead = errors.New("no gh read yet")

// boardView is a board with its Ideas, which only fh knows (ADR 0004).
type boardView struct {
	tracker.Board
	Ideas []ideaView `json:"ideas"`
}

// ideaView is an Idea not yet linked to a Spec, for the Idea column.
type ideaView struct {
	Session string `json:"session"`
	Name    string `json:"name"`
	// Suggest lists the Specs that appeared since the Idea started and no
	// other Idea has, any of which its `/to-spec` may have written.
	Suggest []specRef `json:"suggest"`
}

type specRef struct {
	ID    string `json:"id"`
	Title string `json:"title"`
	Ref   string `json:"ref"`
}

// registerBoardRoutes adds GET /api/board?project=<path>[&refresh=1].
// Local markdown is read fresh on every call; gh results are cached.
// sessions gives the Session links, which make Tickets Implementing, and
// the Ideas. refreshed is called after a Refresh: what fh works out from
// the board (the Inbox's PR items) follows the new read at once.
func registerBoardRoutes(srv *server.Server, projects *project.Registry, b *boards, sessions *session.Manager, refreshed func()) {
	srv.Handle("GET /api/board", func(w http.ResponseWriter, r *http.Request) {
		p, ok := projects.Get(r.URL.Query().Get("project"))
		if !ok {
			server.WriteError(w, http.StatusNotFound, "no such Project")
			return
		}
		refresh := r.URL.Query().Get("refresh") == "1"
		board, read := b.show(p.Path, refresh)
		if refresh {
			// The Session header shows the new PRs through a projects
			// event, without waiting for the next Refresh.
			projects.FetchPRs(p.Path)
			refreshed()
		}
		tracker.Derive(board.Features, sessions.Links(p.Path))
		if read {
			followTracker(p.Path, board, sessions)
		}
		// p.URL is set only for a github.com origin, so a GitHub tracker
		// on another host gets no links (#101).
		if g, ok := gitremote.ParseGitHub(p.URL); ok && board.Tracker == tracker.KindGitHub {
			tracker.LinkIssues(&board, g)
		}
		server.WriteJSON(w, http.StatusOK, withIdeas(p.Path, board, read, sessions))
	})
}

// registerTrackerWrites adds one POST endpoint per write fh runs itself
// (ADR 0008), each taking {"project", "ref", …}, with ref a Spec's or
// Ticket's Ref from the board. After a write the repo's cached gh read is
// expired and its PRs fetched again, so the board read the UI makes next
// shows the change, and changed is called: a label or Roadmap group can
// change a Feature's Autopilot status, which must not wait for Autopilot's
// next look (#217, ADR-0013). A failed write answers with gh's own message.
// leftNow records a Feature the user moved out of Now
// (autopilot.Runner.LeftNow).
func registerTrackerWrites(srv *server.Server, projects *project.Registry, b *boards, changed func(), leftNow func(project, feature string)) {
	srv.Handle("POST /api/tracker/mark-ready", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Project string `json:"project"`
			Ref     string `json:"ref"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.Project == "" {
			server.WriteError(w, http.StatusBadRequest, `send {"project": "…", "ref": "…"}`)
			return
		}
		logAbout(w, req.Project, slog.String("issue", req.Ref))
		p, ok := projects.Get(req.Project)
		if !ok {
			server.WriteError(w, http.StatusNotFound, "no such Project")
			return
		}
		err := tracker.MarkReady(r.Context(), p.Path, req.Ref)
		switch {
		case errors.Is(err, tracker.ErrBadRef) || errors.Is(err, tracker.ErrNoWrites):
			server.WriteError(w, http.StatusBadRequest, err.Error())
			return
		case err != nil:
			// gh (or the file write) failed: the message is its own.
			server.WriteError(w, http.StatusBadGateway, err.Error())
			return
		}
		b.expire(p.Path)
		projects.FetchPRs(p.Path)
		changed()
		w.WriteHeader(http.StatusNoContent)
	})

	// Move a Feature to another Roadmap group (#215, ADR 0005): {"project",
	// "ref", "group"}, with ref the Spec's Ref. The group it leaves is the
	// one the board last read, so on GitHub only that label is removed.
	srv.Handle("POST /api/tracker/roadmap", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Project string `json:"project"`
			Ref     string `json:"ref"`
			Group   string `json:"group"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.Project == "" {
			server.WriteError(w, http.StatusBadRequest, `send {"project": "…", "ref": "…", "group": "now|next|later"}`)
			return
		}
		logAbout(w, req.Project, slog.String("issue", req.Ref))
		p, ok := projects.Get(req.Project)
		if !ok {
			server.WriteError(w, http.StatusNotFound, "no such Project")
			return
		}
		board, read := b.read(p.Path, false)
		if !read && board.Tracker == tracker.KindGitHub {
			// gh failed the read, so the board has no Features; the answer
			// is gh's error, not a bad ref (#275). Unlike Approve spec, a
			// Project with no tracker or an unsupported one still gets 400:
			// no gh ran, and the user can't write a Roadmap group there.
			server.WriteError(w, http.StatusBadGateway, board.Note)
			return
		}
		i := slices.IndexFunc(board.Features, func(f tracker.Feature) bool { return f.Ref == req.Ref })
		if i < 0 {
			// Only a Spec on the board has a Roadmap group.
			server.WriteError(w, http.StatusBadRequest, tracker.ErrBadRef.Error())
			return
		}
		f := board.Features[i]
		if !moveRoadmap(w, r, b, p.Path, f, req.Group) {
			return
		}
		if f.Roadmap == tracker.RoadmapNow && req.Group != tracker.RoadmapNow {
			// No Roadmap candidate for a while: proposing it back at once
			// would undo the move (#702).
			leftNow(p.Path, f.ID)
		}
		changed()
		w.WriteHeader(http.StatusNoContent)
	})
}

// moveRoadmap moves Feature f, as the board of the Project at path just
// read it, to Roadmap group group, and expires the board's cached read;
// Accept at Roadmap candidates moves a Feature to Now the same way (#702).
// The group it leaves is the one that read gave. On failure it writes the
// error and reports false.
func moveRoadmap(w http.ResponseWriter, r *http.Request, b *boards, path string, f tracker.Feature, group string) bool {
	// A move the user made finishes even if the tab goes away meanwhile
	// (a reload, a closed tab); gh still has its timeout.
	err := tracker.SetRoadmap(context.WithoutCancel(r.Context()), path, f.Ref, f.Roadmap, group)
	switch {
	case errors.Is(err, tracker.ErrBadRef) || errors.Is(err, tracker.ErrBadGroup) || errors.Is(err, tracker.ErrNoWrites):
		server.WriteError(w, http.StatusBadRequest, err.Error())
		return false
	case err != nil:
		server.WriteError(w, http.StatusBadGateway, err.Error())
		return false
	}
	b.expire(path)
	return true
}

// withIdeas adds p's Ideas to its board, names each linked Spec's Idea, and
// suggests the Specs an unlinked Idea may have produced. read says the
// tracker was read; an Idea started while it couldn't be learns its known
// Specs from the first board that is.
func withIdeas(project string, board tracker.Board, read bool, sessions *session.Manager) boardView {
	v := boardView{Board: board, Ideas: []ideaView{}}
	ideas := sessions.Ideas(project)
	taken := map[string]bool{}
	for _, i := range ideas {
		if i.Spec != "" {
			taken[i.Spec] = true
			if j := slices.IndexFunc(v.Features, func(f tracker.Feature) bool { return f.ID == i.Spec }); j >= 0 {
				v.Features[j].Idea = i.Name
			}
		}
	}
	for _, i := range ideas {
		if i.Spec != "" {
			continue
		}
		iv := ideaView{Session: i.Session, Name: i.Name, Suggest: []specRef{}}
		switch {
		case !read:
		case !i.SpecsRead:
			_ = sessions.SetKnownSpecs(i.Session, specIDs(board)) // fails only for a Session closed meanwhile, whose Idea is gone
		default:
			for _, f := range v.Features {
				if !f.Closed && !taken[f.ID] && !slices.Contains(i.KnownSpecs, f.ID) {
					iv.Suggest = append(iv.Suggest, specRef{ID: f.ID, Title: f.Title, Ref: f.Ref})
				}
			}
		}
		v.Ideas = append(v.Ideas, iv)
	}
	return v
}

func specIDs(board tracker.Board) []string {
	ids := []string{}
	for _, f := range board.Features {
		ids = append(ids, f.ID)
	}
	return ids
}

type boards struct {
	mu    sync.Mutex
	cache map[string]*ghEntry // repo → its gh reads
	// now is the clock a read's age is measured with (Options.Now).
	now func() time.Time
	// background runs a background read with a context that ends when fh
	// stops, so a running gh call doesn't hold up the stop.
	background func(func(context.Context))
	// failed logs a repo's failed gh read, once per distinct error, so a
	// board that shows nothing and an Autopilot that starts nothing have
	// a reason in fh.log (#719).
	failed readFailures[string]
	// ctx ends when fh stops. A board read's gh call runs under it: the
	// read holds the repo's cache entry during the call, and the Worktree
	// refresh, which Close waits for, may be waiting for that entry (#282).
	// read and kept use it, not a request's context: their result is cached
	// for every caller, so a tab that went away must not turn it into an
	// error for the others. prs still takes its caller's context.
	ctx context.Context
}

// ghEntry is one repository's cached gh read. Its own lock is held during
// a read that a request waits for, so tabs on the same board wait for one
// call, while other Projects' boards don't wait at all. A background read
// holds the lock only to store its result, so requests are answered from
// the old read meanwhile.
type ghEntry struct {
	mu sync.Mutex
	ghResult
	refreshing bool // a background read runs; no second one starts
}

// ghResult is one gh read of a repository.
type ghResult struct {
	at         time.Time
	withIssues bool // issues were read (GitHub boards); local boards need PRs only
	issues     []tracker.Issue
	prs        []tracker.PR
	err        error
}

// read reads repo's board for a caller that acts on it; ok is false when
// its tracker couldn't be read: none, unsupported, or gh failed. Past
// ghCacheFor it waits for a new gh read, and refresh always makes one.
func (b *boards) read(repo string, refresh bool) (board tracker.Board, ok bool) {
	if refresh {
		return b.readFrom(repo, ghNew)
	}
	return b.readFrom(repo, ghCurrent)
}

// show is read for a screen that shows the board, GET /api/board and GET
// /api/roadmap: without refresh, a gh read younger than ghStaleFor is
// taken at once (ADR 0015).
func (b *boards) show(repo string, refresh bool) (board tracker.Board, ok bool) {
	if refresh {
		return b.readFrom(repo, ghNew)
	}
	return b.readFrom(repo, ghLastRead)
}

// readFrom reads repo's board from the gh read want names.
//
// ghNew makes one new gh read. A board that reads gh expires the cached
// read and fetches it under one hold of the entry's lock (gh), so no other
// reader can fetch in between and make gh run twice (#257). A board that
// reads no gh only expires it, so the Worktrees' PRs are read again.
func (b *boards) readFrom(repo string, want ghWant) (board tracker.Board, ok bool) {
	refresh := want == ghNew
	kind, name := tracker.Detect(repo)
	board = tracker.Board{Tracker: kind, Features: []tracker.Feature{}, Untriaged: []tracker.Untriaged{}}
	gh := readsGh(kind, repo)
	if refresh && !gh {
		b.expire(repo)
	}
	switch kind {
	case tracker.KindLocal:
		ok = true
		var prs []tracker.PR
		if gh {
			// Without gh the board skips Review; the Tickets still show.
			if gr := b.gh(b.ctx, repo, false, want); gr.err == nil {
				prs = gr.prs
			}
		}
		board = tracker.ReadLocal(repo, worktree.BranchesAhead(repo, prs), prs)
		if len(board.Features) == 0 {
			board.Note = "No Specs in .scratch yet: run /to-spec in a Session to write one."
		}
	case tracker.KindGitHub:
		gr := b.gh(b.ctx, repo, true, want)
		if gr.err != nil {
			board.Note = tracker.Note(gr.err)
			break
		}
		ok = true
		board = tracker.ReadGitHub(gr.issues, gr.prs, worktree.BranchesAhead(repo, gr.prs))
		if len(board.Features) == 0 {
			board.Note = "No Specs in GitHub yet: run /to-spec in a Session to write one."
		}
	case tracker.KindUnsupported:
		board.Note = name + " is not supported in v1. fh reads GitHub Issues and local markdown."
	case tracker.KindNone:
		board.Note = "No Issue tracker set up: add docs/agents/issue-tracker.md, or run /setup-matt-pocock-skills in a Session."
	}
	if n := len(board.Untriaged); n > 0 && len(board.Features) == 0 {
		// Open issues wait for triage, so writing a Spec isn't the next step.
		if n == 1 {
			board.Note = "No Specs yet; 1 issue needs triage"
		} else {
			board.Note = "No Specs yet; " + strconv.Itoa(n) + " issues need triage"
		}
	}
	return board, ok
}

// readsGh: a board of this kind of tracker in repo reads gh. A GitHub
// board reads its issues and PRs; a local markdown board reads the PRs
// when repo has a GitHub remote.
func readsGh(kind, repo string) bool {
	return kind == tracker.KindGitHub || kind == tracker.KindLocal && tracker.HasGitHubRemote(repo)
}

// kept is repo's board and PRs from the last gh read, without a new one.
// hasBoard is false when the tracker can't be read; for a GitHub board
// that is also when there is no gh read. hasPRs is false when there is no
// gh read of the PRs: a local markdown board is there all the same,
// without its PRs. A board that reads no gh (local markdown without a
// GitHub remote) has no PRs to wait for.
func (b *boards) kept(repo string) (board tracker.Board, prs []tracker.PR, hasBoard, hasPRs bool) {
	if board, hasBoard = b.readFrom(repo, ghKept); !hasBoard {
		return board, nil, false, false
	}
	if !readsGh(board.Tracker, repo) {
		return board, nil, true, true
	}
	gr := b.gh(b.ctx, repo, false, ghKept)
	return board, gr.prs, true, gr.err == nil
}

// specs lists repo's Specs as its board has them now, for a new Idea's
// record; ok is false when the tracker can't be read.
func (b *boards) specs(repo string) (ids []string, ok bool) {
	board, ok := b.read(repo, false)
	return specIDs(board), ok
}

// prs is repo's PRs for its Worktrees, from the same cache as its board, so
// the two share one `gh pr list` per cache period; ok is false when gh
// failed. Ending ctx stops a running gh call.
func (b *boards) prs(ctx context.Context, repo string) (prs []tracker.PR, ok bool) {
	gr := b.gh(ctx, repo, false, ghCurrent)
	return gr.prs, gr.err == nil
}

// entry is repo's cache entry, made on first use.
func (b *boards) entry(repo string) *ghEntry {
	b.mu.Lock()
	defer b.mu.Unlock()
	e, ok := b.cache[repo]
	if !ok {
		e = &ghEntry{}
		b.cache[repo] = e
	}
	return e
}

// expire makes the next gh read of repo call gh.
func (b *boards) expire(repo string) {
	e := b.entry(repo)
	e.mu.Lock()
	defer e.mu.Unlock()
	e.at = time.Time{}
}

// gh returns the repo's gh read, from the cache when it has what's asked
// for and is younger than ghCacheFor. A caller that wants ghLastRead also
// gets one younger than ghStaleFor, which a background read then replaces.
// ghNew always waits for a new read.
func (b *boards) gh(ctx context.Context, repo string, withIssues bool, want ghWant) ghResult {
	refresh := want == ghNew
	e := b.entry(repo)
	e.mu.Lock()
	defer e.mu.Unlock()
	if want == ghKept {
		if e.at.IsZero() || e.err != nil || withIssues && !e.withIssues {
			return ghResult{err: errNoGhRead}
		}
		return e.ghResult
	}
	age := b.now().Sub(e.at)
	fresh := !e.at.IsZero() && age < ghCacheFor
	if fresh && !refresh && (e.withIssues || !withIssues || e.err != nil) {
		return e.ghResult
	}
	if fresh && !refresh {
		// The Worktree refresh read the PRs; the board adds the issues
		// without a second `gh pr list`. A failed issue read isn't kept,
		// so the Worktrees keep their PRs.
		r := e.ghResult
		r.withIssues = true
		if r.issues, r.err = tracker.FetchIssues(ctx, repo); r.err == nil {
			e.ghResult = r
		}
		b.logRead(ctx, repo, r.err)
		return r
	}
	// A failed read is not sent past ghCacheFor: gh may work again. An
	// expired entry (at is zero) is never sent: fh wrote to the tracker.
	if want == ghLastRead && !e.at.IsZero() && age < ghStaleFor && e.err == nil && (e.withIssues || !withIssues) {
		if !e.refreshing {
			e.refreshing = true
			was, issues := e.at, e.withIssues
			b.background(func(ctx context.Context) { b.refreshBehind(ctx, repo, e, was, issues) })
		}
		return e.ghResult
	}
	e.ghResult = b.fetch(ctx, repo, withIssues)
	return e.ghResult
}

// refreshBehind reads repo from gh while requests are answered from e's
// old read, the one made at was, and then replaces it. A failed read keeps
// the old one, which is sent until it is ghStaleFor old. The new read is
// dropped when the entry changed meanwhile: a Refresh stored a newer read,
// or fh wrote to the tracker and expired it, and this read may be from
// before that write.
func (b *boards) refreshBehind(ctx context.Context, repo string, e *ghEntry, was time.Time, withIssues bool) {
	r := b.fetch(ctx, repo, withIssues)
	e.mu.Lock()
	defer e.mu.Unlock()
	e.refreshing = false
	if r.err == nil && e.at.Equal(was) {
		e.ghResult = r
	}
}

// fetch reads repo from gh: its PRs, and its issues when withIssues.
func (b *boards) fetch(ctx context.Context, repo string, withIssues bool) ghResult {
	r := ghResult{at: b.now(), withIssues: withIssues}
	if r.err = tracker.CheckGh(ctx, repo); r.err == nil && withIssues {
		r.issues, r.err = tracker.FetchIssues(ctx, repo)
	}
	if r.err == nil {
		r.prs, r.err = tracker.FetchPRs(ctx, repo)
	}
	b.logRead(ctx, repo, r.err)
	return r
}

// logRead logs a failed gh read of repo, unless the last read failed the
// same way: boards are read every minute and Autopilot looks more often.
// A read that fh's stop cut short is not logged.
func (b *boards) logRead(ctx context.Context, repo string, err error) {
	b.failed.logRead(ctx, repo, err, "board read failed", "repo", repo)
}

// readFailures logs failed gh reads to log, keyed by what was read (a
// repo, a PR), once while the read of a key keeps failing the same way.
// last is the error last logged for each key whose last read failed.
type readFailures[K comparable] struct {
	log  *slog.Logger
	mu   sync.Mutex
	last map[K]string
}

// logRead records how the read of k ended. A failure that differs from
// the last one gets a Warn line with msg, args and gh's error; a success
// forgets k. A read that fh's stop cut short (ctx ended) changes nothing.
func (f *readFailures[K]) logRead(ctx context.Context, k K, err error, msg string, args ...any) {
	if ctx.Err() != nil {
		return
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if err == nil {
		delete(f.last, k)
		return
	}
	// A dial error names addresses, which change from read to read: the
	// server's, IPv4 or IPv6, and for a read error the local port too.
	key := netAddress.ReplaceAllString(err.Error(), "<addr>")
	if f.last[k] == key {
		return
	}
	if f.last == nil {
		f.last = map[K]string{}
	}
	f.last[k] = key
	f.log.Warn(msg, append(args, "err", tracker.Note(err))...)
}

// netAddress is an IPv4 or bracketed IPv6 address with an optional port,
// or two of them as Go writes a connection (local->remote).
var netAddress = regexp.MustCompile(`(?:\d{1,3}(?:\.\d{1,3}){3}|\[[0-9a-fA-F:.]+\])(?::\d+)?(?:->(?:\d{1,3}(?:\.\d{1,3}){3}|\[[0-9a-fA-F:.]+\])(?::\d+)?)?`)
