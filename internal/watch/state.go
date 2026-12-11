// Package watch is the Watch window (fh watch, Spec #705): a terminal view
// of the fh that runs, attached over its HTTP API and /ws like a browser
// tab. fh stays the one owner of state; the window only shows it.
package watch

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/philipsahli/fullharness/internal/autopilot"
	"github.com/philipsahli/fullharness/internal/session"
)

// event is one message from fh: the body of GET /api/state, or one /ws
// message (the first on each connection is the same snapshot). Only the
// fields the window reads are here.
type event struct {
	Type     string              `json:"type"`
	Launch   string              `json:"launch"`
	Projects []projectEntry      `json:"projects"`
	Inbox    []session.InboxItem `json:"inbox"`
	// Autopilot is the snapshot's list, Statuses the "autopilot" event's.
	Autopilot []autopilot.Status `json:"autopilot"`
	Statuses  []autopilot.Status `json:"statuses"`
	// PRItems is the snapshot's list, Items the "prItems" event's.
	PRItems []prItem `json:"prItems"`
	Items   []prItem `json:"items"`
}

type projectEntry struct {
	Path      string `json:"path"`
	Name      string `json:"name"`
	Autopilot bool   `json:"autopilot"`
}

// prItem is a PR item of the Inbox as the UI gets it (internal/app,
// prItem). Only a Merge PR #N item is a wait the window lists.
type prItem struct {
	Kind         string `json:"kind"`
	Project      string `json:"project"`
	Feature      string `json:"feature"`
	FeatureTitle string `json:"featureTitle"`
	Ticket       string `json:"ticket,omitempty"`
	TicketTitle  string `json:"ticketTitle,omitempty"`
	PR           struct {
		Number int `json:"number"`
	} `json:"pr"`
	WaitingSince time.Time `json:"waitingSince"`
}

// prMerge is the kind of a Merge PR #N item (internal/app, itemMerge).
const prMerge = "merge"

// state is what fh last told the window. Only the Bubble Tea goroutine
// touches it.
type state struct {
	launch   string
	projects []projectEntry
	inbox    []session.InboxItem
	statuses []autopilot.Status
	prItems  []prItem
}

// apply takes one message from fh. It reports false for a message the
// window doesn't read, or one it can't decode.
func (s *state) apply(raw []byte) bool {
	var ev event
	if json.Unmarshal(raw, &ev) != nil {
		return false
	}
	switch ev.Type {
	case "snapshot":
		s.launch = ev.Launch
		s.projects = ev.Projects
		s.inbox = ev.Inbox
		s.statuses = ev.Autopilot
		s.prItems = ev.PRItems
	case "projects":
		s.projects = ev.Projects
	case "inbox":
		s.inbox = ev.Inbox
	case "autopilot":
		s.statuses = ev.Statuses
	case "prItems":
		s.prItems = ev.Items
	default:
		return false
	}
	return true
}

// project returns the Project at path, and whether fh listed it.
func (s *state) project(path string) (projectEntry, bool) {
	for _, p := range s.projects {
		if p.Path == path {
			return p, true
		}
	}
	return projectEntry{}, false
}

// nowStatuses are the Autopilot statuses of the Now Features: those of a
// Project with Autopilot on, other than off, in fh's order.
func (s *state) nowStatuses() []autopilot.Status {
	var out []autopilot.Status
	for _, st := range s.statuses {
		if p, ok := s.project(st.Project); !ok || !p.Autopilot || st.Kind == autopilot.StatusOff {
			continue
		}
		out = append(out, st)
	}
	return out
}

// Kinds of wait the window lists.
const (
	waitPermission = "permission"
	waitStop       = "stop point"
	waitMerge      = "merge"
)

// wait is one thing that waits for the user.
type wait struct {
	// key names the wait across messages, so the bell rings only for a
	// new one.
	key   string
	kind  string
	title string
	where string
	since time.Time
}

// waits lists what waits for the user, oldest first: each permission
// request, each Stop point of a Now Feature, and each Merge PR #N item.
// A permission wait's Autopilot status is skipped, since its request is
// listed; so is a Merge Stop point whose PR item is listed. A merge wait
// takes its start from the PR item, which keeps it across the Autopilot
// status's changes (#710).
func (s *state) waits() []wait {
	var out []wait
	for _, it := range s.inbox {
		if it.Request == nil {
			continue
		}
		since := it.WaitingSince
		if since.IsZero() {
			since = it.CreatedAt
		}
		out = append(out, wait{key: "permission\n" + it.ID, kind: waitPermission, title: it.Title,
			where: s.projectName(it.Project) + " · Session " + it.SessionTitle, since: since})
	}
	merges := map[string]bool{}
	for _, p := range s.prItems {
		if p.Kind != prMerge {
			continue
		}
		merges[p.Project+"\n"+p.Ticket] = true
		title := fmt.Sprintf("PR #%d", p.PR.Number)
		if p.TicketTitle != "" {
			title += " " + p.TicketTitle
		}
		out = append(out, wait{key: fmt.Sprintf("merge\n%s\n%d", p.Project, p.PR.Number), kind: waitMerge, title: title,
			where: featureRef(s.projectName(p.Project), p.Feature, p.FeatureTitle), since: p.WaitingSince})
	}
	for _, st := range s.nowStatuses() {
		if st.Kind != autopilot.StatusWaiting || st.Reason == autopilot.ReasonPermission ||
			st.Reason == autopilot.ReasonMerge && merges[st.Project+"\n"+st.Ticket] {
			continue
		}
		where := featureRef(s.projectName(st.Project), st.Feature, "")
		if st.Skill != "" {
			where += " · after /" + st.Skill
			if st.Ticket != "" {
				where += " #" + st.Ticket
			}
		}
		since := st.WaitingSince
		if since.IsZero() {
			since = st.Since
		}
		out = append(out, wait{key: strings.Join([]string{"stop", st.Project, st.Feature, string(st.Reason), st.Ticket}, "\n"),
			kind: waitStop, title: st.Reason.Name(), where: where, since: since})
	}
	slices.SortStableFunc(out, func(a, b wait) int { return a.since.Compare(b.since) })
	return out
}

// projectName is the Project's name as fh lists it, else its folder's.
func (s *state) projectName(path string) string {
	if p, ok := s.project(path); ok && p.Name != "" {
		return p.Name
	}
	return filepath.Base(path)
}

func featureRef(project, feature, title string) string {
	r := project + " #" + feature
	if title != "" {
		r += " " + title
	}
	return r
}
