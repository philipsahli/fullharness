// PROTOTYPE for Spec #705 — throwaway, never merge. Three variants of the Watch window, switch with ←/→.

package main

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"time"
)

// The JSON shapes below copy only the fields the prototype reads from
// /api/state and /ws (internal/autopilot/decision.go, internal/session,
// internal/app/pr_items.go).

type Why struct {
	Reason  string `json:"reason"`
	Ticket  string `json:"ticket,omitempty"`
	Blocker string `json:"blocker,omitempty"`
}

type Status struct {
	Project string    `json:"project"`
	Feature string    `json:"feature"`
	Kind    string    `json:"kind"`
	Skill   string    `json:"skill,omitempty"`
	Ticket  string    `json:"ticket,omitempty"`
	Reason  string    `json:"reason,omitempty"`
	Session string    `json:"session,omitempty"`
	Error   string    `json:"error,omitempty"`
	Tool    string    `json:"tool,omitempty"`
	Request string    `json:"request,omitempty"`
	Why     Why       `json:"why,omitzero"`
	Since   time.Time `json:"since,omitzero"`
	PR      int       `json:"-"` // offline only: fh.log's pr= on merge-waits
}

type Link struct {
	Feature string `json:"feature"`
	Ticket  string `json:"ticket,omitempty"`
}

type Summary struct {
	ID        string    `json:"id"`
	Project   string    `json:"project"`
	Title     string    `json:"title"`
	State     string    `json:"state"`
	Waiting   string    `json:"waiting,omitempty"`
	Autopilot bool      `json:"autopilot,omitempty"`
	Tool      string    `json:"tool,omitempty"`
	Since     time.Time `json:"since"`
	Link      *Link     `json:"link,omitempty"`
}

type InboxItem struct {
	Type         string    `json:"type"`
	ID           string    `json:"id"`
	Session      string    `json:"session"`
	SessionTitle string    `json:"sessionTitle"`
	Project      string    `json:"project"`
	Title        string    `json:"title"`
	Kind         string    `json:"kind"`
	Command      string    `json:"command,omitempty"`
	Always       bool      `json:"always"`
	CreatedAt    time.Time `json:"createdAt"`
}

type PRRecord struct {
	Number int    `json:"number"`
	URL    string `json:"url"`
	State  string `json:"state"`
	Checks string `json:"checks"`
	Head   string `json:"head,omitempty"`
}

type PRItem struct {
	Kind         string   `json:"kind"`
	Project      string   `json:"project"`
	Feature      string   `json:"feature"`
	FeatureTitle string   `json:"featureTitle"`
	Ticket       string   `json:"ticket,omitempty"`
	TicketTitle  string   `json:"ticketTitle,omitempty"`
	PR           PRRecord `json:"pr,omitzero"`
	Session      string   `json:"session,omitempty"`
}

type Project struct {
	Path      string `json:"path"`
	Name      string `json:"name"`
	Autopilot bool   `json:"autopilot"`
}

type Tool struct {
	ID     string `json:"id"`
	Title  string `json:"title"`
	Kind   string `json:"kind"`
	Status string `json:"status"`
}

type Item struct {
	Type       string `json:"type"` // user, agent, tool, permission or notice
	Text       string `json:"text,omitempty"`
	Tool       *Tool  `json:"tool,omitempty"`
	Permission *struct {
		Title string `json:"title"`
	} `json:"permission,omitempty"`
}

type Detail struct {
	Summary
	Transcript []Item `json:"transcript"`
	Seq        int    `json:"seq"`
}

// wsEvent is any message on /ws, the snapshot included. "session" is a
// Summary in a "session" event and a Session ID in item/chunk/closed/reset.
type wsEvent struct {
	Type        string            `json:"type"`
	Launch      string            `json:"launch"`
	Projects    []Project         `json:"projects"`
	Sessions    []Summary         `json:"sessions"`
	Inbox       []InboxItem       `json:"inbox"`
	Autopilot   []Status          `json:"autopilot"` // snapshot
	Statuses    []Status          `json:"statuses"`  // "autopilot" event
	ReasonNames map[string]string `json:"reasonNames"`
	PRItems     []PRItem          `json:"prItems"` // snapshot
	Items       []PRItem          `json:"items"`   // "prItems" event
	Session     json.RawMessage   `json:"session"`
	Seq         int               `json:"seq"`
	Index       int               `json:"index"`
	Item        *Item             `json:"item"`
	Text        string            `json:"text"`
}

type feedEntry struct {
	At   time.Time
	Kind string // status, wait, done, tool, session, info
	Text string
}

type transcript struct {
	items map[int]Item
	seq   int
	asked bool // GET /api/sessions/{id} sent
}

// store holds what fh told us. Only the Bubble Tea goroutine touches it.
type store struct {
	source      string // "live :4815" or "offline: fh.log"
	connected   bool
	connNote    string
	launch      string
	projects    map[string]Project
	sessions    map[string]Summary
	inbox       []InboxItem
	statuses    []Status
	prItems     []PRItem
	reasonNames map[string]string
	titles      map[string]string // project\nfeature -> Feature title (GET /api/roadmap)
	firstSeen   map[string]time.Time
	tr          map[string]*transcript
	feed        []feedEntry
	events      int
	last        time.Time
}

func newStore(source string) *store {
	return &store{source: source, projects: map[string]Project{}, sessions: map[string]Summary{},
		reasonNames: map[string]string{}, titles: map[string]string{}, firstSeen: map[string]time.Time{},
		tr: map[string]*transcript{}}
}

func (s *store) add(at time.Time, kind, format string, a ...any) {
	s.feed = append(s.feed, feedEntry{At: at, Kind: kind, Text: fmt.Sprintf(format, a...)})
	if len(s.feed) > 2000 {
		s.feed = s.feed[len(s.feed)-1500:]
	}
}

func skey(st Status) string { return st.Project + "\n" + st.Feature }

func (s *store) autopilotOn(project string) bool {
	p, ok := s.projects[project]
	return !ok || p.Autopilot // unknown Project (offline): assume on
}

func (s *store) reasonText(r string) string {
	if t, ok := s.reasonNames[r]; ok && t != "" {
		return t
	}
	return r
}

// apply takes one /ws message (or the /api/state snapshot) and diffs it
// against what we had, to fill the feed.
func (s *store) apply(ev wsEvent, at time.Time) {
	s.events++
	s.last = at
	switch ev.Type {
	case "snapshot":
		first := s.launch == ""
		if !first && ev.Launch != s.launch {
			s.add(at, "info", "fh restarted (new launch)")
		}
		s.launch = ev.Launch
		s.projects = map[string]Project{}
		for _, p := range ev.Projects {
			s.projects[p.Path] = p
		}
		s.sessions = map[string]Summary{}
		for _, x := range ev.Sessions {
			s.sessions[x.ID] = x
		}
		if ev.ReasonNames != nil {
			s.reasonNames = ev.ReasonNames
		}
		s.setStatuses(ev.Autopilot, at, first)
		s.setInbox(ev.Inbox, at, first)
		s.setPRItems(ev.PRItems, at, first)
	case "projects":
		for _, p := range ev.Projects {
			s.projects[p.Path] = p
		}
	case "autopilot":
		s.setStatuses(ev.Statuses, at, false)
	case "inbox":
		s.setInbox(ev.Inbox, at, false)
	case "prItems":
		s.setPRItems(ev.Items, at, false)
	case "session":
		var sum Summary
		if json.Unmarshal(ev.Session, &sum) != nil {
			return
		}
		old, had := s.sessions[sum.ID]
		s.sessions[sum.ID] = sum
		if sum.Autopilot && (!had || old.State != sum.State) {
			from := "new"
			if had {
				from = old.State
			}
			s.add(at, "session", "session %s %s → %s  %s", short(sum.ID), from, sum.State, sum.Title)
		}
	case "closed":
		var id string
		_ = json.Unmarshal(ev.Session, &id)
		delete(s.sessions, id)
	case "reset":
		var id string
		_ = json.Unmarshal(ev.Session, &id)
		delete(s.tr, id)
	case "item", "chunk":
		var id string
		if json.Unmarshal(ev.Session, &id) != nil {
			return
		}
		t := s.tr[id]
		if t == nil {
			t = &transcript{items: map[int]Item{}}
			s.tr[id] = t
		}
		if ev.Seq != 0 && ev.Seq <= t.seq {
			return // already in the fetched Detail
		}
		if ev.Seq > t.seq {
			t.seq = ev.Seq
		}
		if ev.Type == "chunk" {
			it := t.items[ev.Index]
			if it.Type == "" {
				it.Type = "agent"
			}
			it.Text += ev.Text
			t.items[ev.Index] = it
			return
		}
		if ev.Item == nil {
			return
		}
		_, had := t.items[ev.Index]
		t.items[ev.Index] = *ev.Item
		if ev.Item.Type == "tool" && ev.Item.Tool != nil && !had && s.sessions[id].Autopilot {
			s.add(at, "tool", "  %s ⏵ %s", short(id), toolText(ev.Item.Tool))
		}
	}
}

func (s *store) setDetail(d Detail) {
	t := &transcript{items: map[int]Item{}, seq: d.Seq, asked: true}
	if old := s.tr[d.ID]; old != nil {
		// keep events newer than the Detail
		for i, it := range old.items {
			if i >= len(d.Transcript) {
				t.items[i] = it
			}
		}
		if old.seq > t.seq {
			t.seq = old.seq
		}
	}
	for i, it := range d.Transcript {
		t.items[i] = it
	}
	s.tr[d.ID] = t
}

func (s *store) setStatuses(next []Status, at time.Time, first bool) {
	prev := map[string]Status{}
	for _, st := range s.statuses {
		prev[skey(st)] = st
	}
	for _, st := range next {
		k := skey(st)
		p, had := prev[k]
		changed := !had || p.Kind != st.Kind || p.Reason != st.Reason || p.Skill != st.Skill || p.Ticket != st.Ticket || p.Session != st.Session
		if changed {
			s.firstSeen[k] = at
		}
		if first || !changed || !s.autopilotOn(st.Project) || (st.Kind == "off" && (!had || p.Kind == "off")) {
			continue
		}
		from := "—"
		if had {
			from = p.Kind
			if p.Reason != "" {
				from += " (" + p.Reason + ")"
			}
		}
		to := st.Kind
		if st.Reason != "" {
			to += " (" + st.Reason + ")"
		}
		step := stepText(st)
		s.add(at, "status", "#%s %s → %s %s", st.Feature, from, to, step)
		if st.Kind == "waiting" || st.Reason == "merge-waits" {
			s.add(at, "wait", "! #%s waits on you: %s", st.Feature, s.reasonText(st.Reason))
		} else if had && (p.Kind == "waiting" || p.Reason == "merge-waits") {
			s.add(at, "done", "✓ #%s no longer waits (%s)", st.Feature, p.Reason)
		}
	}
	s.statuses = next
}

func (s *store) setInbox(next []InboxItem, at time.Time, first bool) {
	prev := map[string]InboxItem{}
	for _, it := range s.inbox {
		prev[it.ID] = it
	}
	now := map[string]bool{}
	for _, it := range next {
		now[it.ID] = true
		if _, had := prev[it.ID]; !had && !first {
			s.add(at, "wait", "! permission asked  %s: %s", short(it.Session), it.Title)
		}
	}
	for id, it := range prev {
		if !now[id] {
			s.add(at, "done", "✓ permission settled %s: %s (waited %s)", short(it.Session), it.Title, dur(at.Sub(it.CreatedAt)))
		}
	}
	s.inbox = next
}

func prKey(p PRItem) string { return fmt.Sprintf("%s\n%s\n%d", p.Kind, p.Project, p.PR.Number) }

func (s *store) setPRItems(next []PRItem, at time.Time, first bool) {
	prev := map[string]bool{}
	for _, p := range s.prItems {
		prev[prKey(p)] = true
	}
	now := map[string]bool{}
	for _, p := range next {
		k := prKey(p)
		now[k] = true
		if _, ok := s.firstSeen["pr\n"+k]; !ok {
			s.firstSeen["pr\n"+k] = at
		}
		if !prev[k] && !first {
			s.add(at, "wait", "! PR #%d %s: %s", p.PR.Number, p.Kind, p.TicketTitle)
		}
	}
	for _, p := range s.prItems {
		if !now[prKey(p)] {
			s.add(at, "done", "✓ PR #%d no longer waits (%s)", p.PR.Number, p.Kind)
		}
	}
	s.prItems = next
}

// ---- derived views ----

// nowStatuses: one per Now Feature of a Project with Autopilot on.
func (s *store) nowStatuses() []Status {
	var out []Status
	for _, st := range s.statuses {
		if st.Kind == "off" || !s.autopilotOn(st.Project) {
			continue
		}
		out = append(out, st)
	}
	rank := map[string]int{"waiting": 0, "running": 1, "failed": 2, "idle": 3, "done": 4}
	sort.SliceStable(out, func(i, j int) bool { return rank[out[i].Kind] < rank[out[j].Kind] })
	return out
}

func (s *store) since(st Status) time.Time {
	if !st.Since.IsZero() {
		return st.Since
	}
	return s.firstSeen[skey(st)]
}

type waitItem struct {
	Kind    string // permission, stop, merge, pr
	Title   string
	Detail  string
	Since   time.Time
	Keys    string // "[a]llow [d]eny [A]lways"
	Session string
	Feature string
	// stub request description per key
	stub map[string]string
}

func (s *store) waits() []waitItem {
	var out []waitItem
	for _, it := range s.inbox {
		w := waitItem{Kind: "permission", Title: it.Title, Since: it.CreatedAt, Session: it.Session,
			Detail: fmt.Sprintf("session %s · %s", short(it.Session), it.SessionTitle), stub: map[string]string{}}
		if l := s.sessions[it.Session].Link; l != nil {
			w.Feature = l.Feature
			w.Detail = fmt.Sprintf("#%s · %s", l.Feature, w.Detail)
		}
		route := "POST /api/inbox/" + it.ID + "/answer"
		w.stub["a"] = route + ` {"choice":"allow"}`
		w.stub["d"] = route + ` {"choice":"deny"}`
		w.Keys = "[a]llow [d]eny"
		if it.Always {
			w.stub["A"] = route + ` {"choice":"always"}`
			w.Keys += " [A]lways"
		}
		out = append(out, w)
	}
	merged := map[string]bool{}
	for _, p := range s.prItems {
		w := waitItem{Kind: "pr", Since: s.firstSeen["pr\n"+prKey(p)], Session: p.Session, Feature: p.Feature, stub: map[string]string{}}
		w.Title = fmt.Sprintf("PR #%d %s", p.PR.Number, p.TicketTitle)
		w.Detail = fmt.Sprintf("#%s %s · %s · checks %s", p.Feature, p.FeatureTitle, p.Kind, orDash(p.PR.Checks))
		switch p.Kind {
		case "merge":
			w.Kind = "merge"
			merged[p.Project+"\n"+p.Ticket] = true
			w.Keys = "[m]erge (y/N)"
			w.stub["m"] = fmt.Sprintf(`POST /api/prs/merge {"project":%q,"number":%d,"head":%q,"method":"squash"}`, base(p.Project), p.PR.Number, shortHead(p.PR.Head))
		case "conflict":
			w.Keys = "[x] fix conflicts"
			w.stub["x"] = fmt.Sprintf(`POST /api/prs/fix-conflicts {"project":%q,"number":%d}`, base(p.Project), p.PR.Number)
		case "closeSpec":
			w.Title = fmt.Sprintf("Close Spec #%s %s", p.Feature, p.FeatureTitle)
			w.Keys = "[s] close spec"
			w.stub["s"] = fmt.Sprintf(`POST /api/specs/close {"project":%q,"feature":%q}`, base(p.Project), p.Feature)
		default:
			w.Keys = "[o] open in app"
		}
		out = append(out, w)
	}
	for _, st := range s.statuses {
		if !s.autopilotOn(st.Project) || st.Kind == "off" {
			continue
		}
		body := fmt.Sprintf(`{"project":%q,"feature":%q}`, base(st.Project), st.Feature)
		switch {
		case st.Kind == "waiting" && st.Reason == "permission":
			continue // the Inbox item is listed already
		case st.Kind == "waiting":
			w := waitItem{Kind: "stop", Since: s.since(st), Session: st.Session, Feature: st.Feature, stub: map[string]string{}}
			w.Title = fmt.Sprintf("Stop point: %s", s.reasonText(st.Reason))
			w.Detail = fmt.Sprintf("#%s %s %s", st.Feature, s.title(st), stepText(st))
			switch st.Reason {
			case "spec-approval":
				w.Keys = "[y] approve [r] reject"
				w.stub["y"] = "POST /api/autopilot/approve " + body
				w.stub["r"] = "POST /api/autopilot/reject " + body
			case "screenshot-review":
				w.Keys = "[g] looks good [c] request changes"
				w.stub["g"] = "POST /api/autopilot/looks-good " + body
				w.stub["c"] = "POST /api/autopilot/request-changes " + body
			default:
				w.Keys = "[o] open Session in app"
			}
			out = append(out, w)
		case st.Reason == "merge-waits" && !merged[st.Project+"\n"+st.Why.Ticket] && !merged[st.Project+"\n"+st.Ticket]:
			t := cmpOr(st.Why.Ticket, st.Ticket)
			w := waitItem{Kind: "merge", Since: s.since(st), Feature: st.Feature, stub: map[string]string{}}
			if st.PR != 0 {
				w.Title = fmt.Sprintf("PR #%d (Ticket #%s) waits for your merge", st.PR, t)
			} else {
				w.Title = fmt.Sprintf("Ticket #%s: PR waits for your merge", t)
			}
			w.Detail = fmt.Sprintf("#%s %s", st.Feature, s.title(st))
			w.Keys = "[m]erge (y/N)"
			w.stub["m"] = fmt.Sprintf(`POST /api/prs/merge {"project":%q,"number":%d,...}  (PR from prItems)`, base(st.Project), st.PR)
			out = append(out, w)
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Since.Before(out[j].Since) })
	return out
}

func (s *store) title(st Status) string {
	return s.titles[st.Project+"\n"+st.Feature]
}

// followable: the Sessions of Autopilot turns that run or wait, first.
func (s *store) followable() []string {
	var ids []string
	seen := map[string]bool{}
	for _, st := range s.nowStatuses() {
		if st.Session != "" && (st.Kind == "running" || st.Kind == "waiting") && !seen[st.Session] {
			if _, ok := s.sessions[st.Session]; ok {
				ids = append(ids, st.Session)
				seen[st.Session] = true
			}
		}
	}
	var rest []Summary
	for _, x := range s.sessions {
		if x.Autopilot && !seen[x.ID] && x.State != "exited" {
			rest = append(rest, x)
		}
	}
	sort.Slice(rest, func(i, j int) bool { return rest[i].Since.After(rest[j].Since) })
	for _, x := range rest {
		ids = append(ids, x.ID)
	}
	return ids
}

// followLines renders a Session's transcript, one line per item, newest last.
func (s *store) followLines(id string, n int) []string {
	t := s.tr[id]
	if t == nil {
		return nil
	}
	idx := make([]int, 0, len(t.items))
	for i := range t.items {
		idx = append(idx, i)
	}
	sort.Ints(idx)
	if len(idx) > n {
		idx = idx[len(idx)-n:]
	}
	var out []string
	for _, i := range idx {
		it := t.items[i]
		switch it.Type {
		case "tool":
			if it.Tool != nil {
				out = append(out, statusMark(it.Tool.Status)+" "+toolText(it.Tool))
			}
		case "agent":
			out = append(out, "» "+flat(it.Text))
		case "user":
			out = append(out, "you: "+flat(it.Text))
		case "permission":
			t := ""
			if it.Permission != nil {
				t = it.Permission.Title
			}
			out = append(out, "? permission: "+t)
		default:
			out = append(out, "· "+flat(it.Text))
		}
	}
	return out
}

// lastTool is the newest tool call of a Session, for B's "now:" line.
func (s *store) lastTool(id string) (Tool, bool) {
	t := s.tr[id]
	if t == nil {
		return Tool{}, false
	}
	best := -1
	for i, it := range t.items {
		if it.Type == "tool" && it.Tool != nil && i > best {
			best = i
		}
	}
	if best < 0 {
		return Tool{}, false
	}
	return *t.items[best].Tool, true
}

// ---- small helpers ----

func stepText(st Status) string {
	var b []string
	if st.Skill != "" {
		b = append(b, st.Skill)
	}
	if st.Ticket != "" {
		b = append(b, "#"+st.Ticket)
	}
	return strings.Join(b, " ")
}

func toolText(t *Tool) string {
	title := flat(t.Title)
	if t.Kind != "" && !strings.HasPrefix(strings.ToLower(title), t.Kind) {
		return t.Kind + " " + title
	}
	return title
}

func statusMark(s string) string {
	switch s {
	case "completed":
		return "✓"
	case "failed":
		return "✗"
	default:
		return "…"
	}
}

func flat(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	return s
}

func short(id string) string {
	if len(id) > 4 {
		return id[:4]
	}
	return id
}

func shortHead(h string) string {
	if len(h) > 7 {
		return h[:7]
	}
	return h
}

func base(p string) string {
	if i := strings.LastIndex(p, "/"); i >= 0 {
		return p[i+1:]
	}
	return p
}

func orDash(s string) string {
	if s == "" {
		return "—"
	}
	return s
}

func cmpOr(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

func dur(d time.Duration) string {
	if d < 0 {
		d = 0
	}
	switch {
	case d < time.Minute:
		return fmt.Sprintf("%ds", int(d.Seconds()))
	case d < time.Hour:
		return fmt.Sprintf("%dm", int(d.Minutes()))
	case d < 24*time.Hour:
		return fmt.Sprintf("%dh%02dm", int(d.Hours()), int(d.Minutes())%60)
	default:
		return fmt.Sprintf("%dd%02dh", int(d.Hours())/24, int(d.Hours())%24)
	}
}
