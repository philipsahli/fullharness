package app

import (
	"cmp"
	"log/slog"
	"slices"
	"strconv"
	"sync"
	"time"

	"github.com/philipsahli/fullharness/internal/autopilot/status"
)

// The groups of waits: an Autopilot status's (status.WaitOf) and a PR
// item's. Each is worked out on its own, from its own read of the
// tracker, so each forgets only its own waits.
const (
	waitGroupStatus = "autopilot"
	waitGroupItem   = "item"
)

// waitID names one wait for the user (#710). An Autopilot status's wait is
// its status.Wait. A PR item's is its kind with its PR (Merge PR #N,
// Conflicts with main), its Feature (Close Spec #N) or its branch (#N has
// a branch but no Session): the item stays the same wait while its checks,
// its Merge or Update branch, or its Session change.
type waitID struct {
	Group   string `json:"group"`
	Project string `json:"project"`
	Feature string `json:"feature,omitempty"`
	Ticket  string `json:"ticket,omitempty"`
	Class   string `json:"class"`         // status.Wait's Class, or the item's kind
	Ref     string `json:"ref,omitempty"` // an item's PR number or branch
}

// savedWait is one entry of state.json's waits.
type savedWait struct {
	waitID
	Since time.Time `json:"since"`
}

// waitStarts keeps when each open wait for the user began, and saves them
// in state.json, so "waited 3h" stays right across a restart (#710). A
// wait is open while the round that works out its group lists it; a round
// that couldn't read a Project's tracker forgets none of that Project's
// waits, so a gh outage at the start doesn't reset them.
type waitStarts struct {
	save func(any) error // state.Store.SetWaits
	log  *slog.Logger

	mu    sync.Mutex
	since map[waitID]time.Time
}

// newWaitStarts reads the saved starts with load (state.Store.Waits).
func newWaitStarts(load func(any) error, save func(any) error, log *slog.Logger) (*waitStarts, error) {
	var saved []savedWait
	if err := load(&saved); err != nil {
		return nil, err
	}
	w := &waitStarts{save: save, log: log, since: map[waitID]time.Time{}}
	for _, s := range saved {
		w.since[s.waitID] = s.Since
	}
	return w, nil
}

// mark returns the start of each wait in ids, all of group and project:
// the one kept, or now for a wait that is new. With prune, it forgets the
// waits of group and project that ids doesn't list: they ended.
func (w *waitStarts) mark(group, project string, prune bool, ids []waitID) map[waitID]time.Time {
	w.mu.Lock()
	defer w.mu.Unlock()
	out := map[waitID]time.Time{}
	changed := false
	now := time.Now().UTC()
	for _, id := range ids {
		at, ok := w.since[id]
		if !ok {
			at, w.since[id], changed = now, now, true
		}
		out[id] = at
	}
	if prune {
		for id := range w.since {
			if _, open := out[id]; !open && id.Group == group && id.Project == project {
				delete(w.since, id)
				changed = true
			}
		}
	}
	if changed {
		w.persist()
	}
	return out
}

// keep forgets the waits of every Project not in projects: one removed.
func (w *waitStarts) keep(projects map[string]bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	changed := false
	for id := range w.since {
		if !projects[id.Project] {
			delete(w.since, id)
			changed = true
		}
	}
	if changed {
		w.persist()
	}
}

// persist saves the starts, in a stable order; the caller holds w.mu. A
// failed save is logged: the starts in memory stay right until fh quits.
func (w *waitStarts) persist() {
	out := make([]savedWait, 0, len(w.since))
	for id, at := range w.since {
		out = append(out, savedWait{waitID: id, Since: at})
	}
	slices.SortFunc(out, func(a, b savedWait) int {
		return cmp.Or(cmp.Compare(a.Group, b.Group), cmp.Compare(a.Project, b.Project), cmp.Compare(a.Feature, b.Feature),
			cmp.Compare(a.Ticket, b.Ticket), cmp.Compare(a.Class, b.Class), cmp.Compare(a.Ref, b.Ref))
	})
	if err := w.save(out); err != nil {
		w.log.Error("save wait starts to state.json", "err", err)
	}
}

// statuses sets WaitingSince on each of project's statuses that names a
// wait, from a fresh read of its tracker, and forgets its waits that
// ended: only with prsRead, since without its PRs a board can't tell a
// merge wait that ended from one it didn't see. A permission wait keeps
// its request's start (status.WaitOf).
func (w *waitStarts) statuses(project string, list []status.Status, prsRead bool) []status.Status {
	var ids []waitID
	of := map[int]waitID{}
	for i, s := range list {
		wt, ok := status.WaitOf(s)
		if !ok {
			continue
		}
		id := waitID{Group: waitGroupStatus, Project: wt.Project, Feature: wt.Feature, Ticket: wt.Ticket, Class: wt.Class}
		ids = append(ids, id)
		of[i] = id
	}
	since := w.mark(waitGroupStatus, project, prsRead, ids)
	for i, id := range of {
		list[i].WaitingSince = since[id]
	}
	return list
}

// items sets WaitingSince on each PR item. read: the Project's board and
// PRs were both read in this round, so its waits not in items ended.
func (w *waitStarts) items(items []prItem, read map[string]bool) []prItem {
	byProject := map[string][]int{}
	for i, it := range items {
		byProject[it.Project] = append(byProject[it.Project], i)
	}
	for project := range read {
		if _, ok := byProject[project]; !ok {
			byProject[project] = nil
		}
	}
	for project, idx := range byProject {
		ids := make([]waitID, len(idx))
		for k, i := range idx {
			ids[k] = itemWait(items[i])
		}
		since := w.mark(waitGroupItem, project, read[project], ids)
		for k, i := range idx {
			items[i].WaitingSince = since[ids[k]]
		}
	}
	return items
}

// itemWait is the wait of PR item it.
func itemWait(it prItem) waitID {
	id := waitID{Group: waitGroupItem, Project: it.Project, Feature: it.Feature, Ticket: it.Ticket, Class: it.Kind}
	switch it.Kind {
	case itemMerge, itemConflict:
		id.Ref = strconv.Itoa(it.PR.Number)
	case itemNoSession:
		id.Ref = it.Branch
	}
	return id
}
