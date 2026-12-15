// Package watch is the Watch window (fh watch, Spec #705): a terminal view
// of the fh that runs, attached over its HTTP API and /ws like a browser
// tab. fh stays the one owner of state; the window only shows it.
package watch

import (
	"cmp"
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
	// Sessions is the snapshot's list. Session is a "session" event's
	// summary, or the ID of the Session a "closed" event removes.
	Sessions []sessionEntry  `json:"sessions"`
	Session  json.RawMessage `json:"session"`
}

// sessionEntry is a Session summary as the UI gets it; only the window's
// fields (session.Summary).
type sessionEntry struct {
	ID        string `json:"id"`
	CanReopen bool   `json:"canReopen"`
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
		Number int    `json:"number"`
		Head   string `json:"head"`
		// Merge is behind or updated while fh offers no Merge for it
		// (tracker.PRRecord.Merge).
		Merge string `json:"merge"`
	} `json:"pr"`
	AlsoClose    bool      `json:"alsoClose"`
	WaitingSince time.Time `json:"waitingSince"`
}

// The kinds of a Merge PR #N and a Conflicts with main item
// (internal/app, itemMerge and itemConflict).
const (
	prMerge    = "merge"
	prConflict = "conflict"
)

// state is what fh last told the window. Only the Bubble Tea goroutine
// touches it.
type state struct {
	launch   string
	projects []projectEntry
	inbox    []session.InboxItem
	statuses []autopilot.Status
	prItems  []prItem
	sessions map[string]sessionEntry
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
		s.sessions = map[string]sessionEntry{}
		for _, x := range ev.Sessions {
			s.sessions[x.ID] = x
		}
	case "session":
		var x sessionEntry
		if json.Unmarshal(ev.Session, &x) != nil || s.sessions == nil {
			return false
		}
		s.sessions[x.ID] = x
	case "closed":
		var id string
		if json.Unmarshal(ev.Session, &id) != nil {
			return false
		}
		delete(s.sessions, id)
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
// Project with Autopilot on, other than off, in fh's order. Not the
// Project's own status (projectStops).
func (s *state) nowStatuses() []autopilot.Status {
	var out []autopilot.Status
	for _, st := range s.statuses {
		if p, ok := s.project(st.Project); !ok || !p.Autopilot || st.Kind == autopilot.StatusOff || st.OfProject() {
			continue
		}
		out = append(out, st)
	}
	return out
}

// projectStops are the Stop points of the Projects themselves, with no
// Feature: Roadmap candidates (#702), of a Project with Autopilot on.
func (s *state) projectStops() []autopilot.Status {
	var out []autopilot.Status
	for _, st := range s.statuses {
		if p, ok := s.project(st.Project); !ok || !p.Autopilot || !st.OfProject() || st.Kind != autopilot.StatusWaiting {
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
	// to names the wait to the routes that answer it (answer.go).
	to target
}

// waits lists what waits for the user, oldest first: each permission
// request, each Stop point of a Now Feature or of a Project, and each
// Merge PR #N item.
// A permission wait's Autopilot status is skipped, since its request is
// listed; so is a Merge Stop point whose PR item is listed. A merge wait
// takes its start from the PR item, which keeps it across the Autopilot
// status's changes (#710).
func (s *state) waits() []wait {
	var out []wait
	for _, it := range s.inbox {
		// By type: an item of another type may carry the same fields, and
		// the allow keys would answer it.
		if it.Type != session.InboxPermission || it.Request == nil {
			continue
		}
		since := it.WaitingSince
		if since.IsZero() {
			since = it.CreatedAt
		}
		out = append(out, wait{key: "permission\n" + it.ID, kind: waitPermission, title: it.Title,
			where: s.projectName(it.Project) + " · Session " + it.SessionTitle, since: since,
			to: target{request: it.ID, always: it.Always, project: it.Project, session: it.Session}})
	}
	merges := map[string]bool{}
	// The merge waits of each Feature, by Project and Feature, for a Merge
	// Stop point with no Ticket to name.
	byFeature := map[string][]string{}
	conflicts := map[string]int{} // the PR of each Conflicts with main item
	for _, p := range s.prItems {
		if p.Kind == prConflict {
			conflicts[p.Project+"\n"+p.Ticket] = p.PR.Number
		}
		if p.Kind != prMerge {
			continue
		}
		key := mergeKey(p.Project, p.Ticket, p.PR.Number)
		merges[key] = true
		byFeature[p.Project+"\n"+p.Feature] = append(byFeature[p.Project+"\n"+p.Feature], key)
		title := fmt.Sprintf("PR #%d", p.PR.Number)
		if p.TicketTitle != "" {
			title += " " + p.TicketTitle
		}
		since := p.WaitingSince
		if since.IsZero() {
			since = s.mergeStatusSince(p.Project, p.Ticket)
		}
		out = append(out, wait{key: key, kind: waitMerge, title: title,
			where: featureRef(s.projectName(p.Project), p.Feature, p.FeatureTitle), since: since,
			to: target{project: p.Project, feature: p.Feature, ticket: p.Ticket, pr: p.PR.Number, head: p.PR.Head,
				mergeHold: p.PR.Merge, closeTicket: p.AlsoClose}})
	}
	for _, st := range s.nowStatuses() {
		if st.Kind != autopilot.StatusWaiting || st.Reason == autopilot.ReasonPermission {
			continue
		}
		where := featureRef(s.projectName(st.Project), st.Feature, "")
		if st.Skill != "" {
			where += " · after /" + st.Skill
			if st.Ticket != "" {
				where += " #" + st.Ticket
			}
		}
		w := wait{key: strings.Join([]string{"stop", st.Project, st.Feature, string(st.Reason), st.Ticket}, "\n"),
			kind: waitStop, title: st.Reason.Name(), where: where, since: statusSince(st),
			to: target{project: st.Project, feature: st.Feature, ticket: st.Ticket, reason: st.Reason, session: st.Session,
				pr: conflicts[st.Project+"\n"+st.Ticket], reopen: s.sessions[st.Session].CanReopen}}
		if st.Reason == autopilot.ReasonMerge {
			// fh sends the Feature's Merge Stop point before its Merge PR
			// #N item (the "autopilot" event, then "prItems"): the same
			// wait, so it has the item's key, and the item replaces it.
			w.key, w.kind = mergeKey(st.Project, st.Ticket, 0), waitMerge
			if st.Ticket == "" {
				// No Ticket to match the item on: the Feature's one merge
				// item is this wait; with none or several, the Stop point
				// is a wait of its own, named by its Feature. Should the
				// status come before its item, the key changes and the
				// bell rings twice. fh doesn't send such a Stop point
				// today: Autopilot stops at Merge only after a Ticket's
				// review (autopilot.Runner.review), so this guards a
				// malformed status, no case fh reaches.
				w.key = "merge\n" + st.Project + "\nfeature " + st.Feature
				if keys := byFeature[st.Project+"\n"+st.Feature]; len(keys) == 1 {
					w.key = keys[0]
				}
			}
			if merges[w.key] {
				continue
			}
			w.title = "A PR waits for your merge"
			if st.Ticket != "" {
				w.title = "Ticket #" + st.Ticket + ": its PR waits for your merge"
			}
		}
		out = append(out, w)
	}
	for _, st := range s.projectStops() {
		// Its answers name Features of the list, which the window can't
		// pick: it has no keys, and is answered in the app.
		out = append(out, wait{key: strings.Join([]string{"stop", st.Project, "", string(st.Reason)}, "\n"),
			kind: waitStop, title: st.Reason.Name() + " · " + s.projectName(st.Project),
			where: "#" + strings.Join(autopilot.CandidateIDs(st.Candidates), ", #"), since: statusSince(st),
			to: target{project: st.Project, reason: st.Reason}})
	}
	slices.SortStableFunc(out, func(a, b wait) int {
		// A wait of unknown start (a PR item from an fh before #710 with no
		// Autopilot status to fall back on) goes last, in fh's order: a
		// zero time would sort it first.
		if a.since.IsZero() || b.since.IsZero() {
			return cmp.Compare(boolInt(a.since.IsZero()), boolInt(b.since.IsZero()))
		}
		return a.since.Compare(b.since)
	})
	return out
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

// mergeKey names a merge wait by its Project and Ticket, which both its
// Autopilot status and its PR item carry. A PR item of a PR opened by
// hand may have no Ticket; then its PR number names it.
func mergeKey(project, ticket string, pr int) string {
	if ticket == "" {
		return fmt.Sprintf("merge\n%s\npr %d", project, pr)
	}
	return "merge\n" + project + "\n" + ticket
}

// statusSince is when the wait st names began: its waitingSince, else,
// from an fh before #710, when the status began.
func statusSince(st autopilot.Status) time.Time {
	if !st.WaitingSince.IsZero() {
		return st.WaitingSince
	}
	return st.Since
}

// mergeStatusSince is the start of the merge wait the Autopilot statuses
// name for a Ticket: the fallback for a PR item without waitingSince. A
// PR item with no Ticket has none: a status of no Ticket may name another
// PR.
func (s *state) mergeStatusSince(project, ticket string) time.Time {
	if ticket == "" {
		return time.Time{}
	}
	for _, st := range s.statuses {
		if st.Project == project && (st.Ticket == ticket || st.Why.Ticket == ticket) &&
			(st.Reason == autopilot.ReasonMerge || st.Reason == autopilot.ReasonMergeWaits) {
			return statusSince(st)
		}
	}
	return time.Time{}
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
