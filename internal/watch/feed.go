package watch

import (
	"cmp"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"github.com/philipsahli/fullharness/internal/autopilot"
	"github.com/philipsahli/fullharness/internal/session"
)

// The feed (#709) is the window's lower part, read-only and newest last:
// Autopilot status changes of the Now Features, waits that start and end,
// and the followed Session's tool calls and text. It has no prompt box;
// typing to a Session stays in the app (ADR 0027).

// feedCap is how many entries the feed keeps; the window shows the last
// ones that fit.
const feedCap = 500

// Kinds of feed entry; the view styles each.
const (
	entryStatus  = "status"
	entryWait    = "wait"
	entryEnded   = "ended"
	entryFollow  = "follow"
	entrySession = "session" // a line of the followed Session
)

type entry struct {
	at   time.Time
	kind string
	text string
	// agent is the Agent's text of an agent item as sent, which chunks
	// extend; text is it on one line.
	agent string
	// seq is the conversation event the entry shows last (session.Detail).
	seq int
}

// itemKey names one item of a Session's conversation.
type itemKey struct {
	session string
	index   int
}

// feed is what the feed shows and what it compares the next message with.
// Only the Bubble Tea goroutine touches it.
type feed struct {
	entries []*entry
	// items are the entries of the followed Session's items: an item event
	// replaces its entry (a tool call that completes), a chunk extends it.
	items map[itemKey]*entry
	// started: the first snapshot came. What it lists was there before
	// the window opened and gets no line.
	started  bool
	statuses map[string]autopilot.Status // by Project and Feature
	waits    map[string]wait             // by key
	sessions map[string]sessionInfo
	// picked is the Session the user chose with tab; following is the one
	// followed now. hidden hides the Session's lines.
	picked, following string
	hidden            bool
	// followLine is the line that says the feed follows following; the
	// lines fetched from its conversation go after it. seq is the last
	// conversation event of the fetched Detail: an event up to it is in
	// the Detail already.
	followLine *entry
	seq        int
}

// feedEvent is the part of a /ws message the feed reads beyond state's.
type feedEvent struct {
	Type     string          `json:"type"`
	Sessions []sessionInfo   `json:"sessions"`
	Session  json.RawMessage `json:"session"`
	Seq      int             `json:"seq"`
	Index    int             `json:"index"`
	Item     *session.Item   `json:"item"`
	Text     string          `json:"text"`
}

// feedMsg is a message for the feed that is not a /ws message: the answer
// of a command it started.
type feedMsg interface{ feed() }

// detailMsg is a followed Session's conversation, as GET
// /api/sessions/{id} returned it.
type detailMsg struct {
	id     string
	detail session.Detail
	err    error
}

// openedMsg says whether o opened Session id in the browser.
type openedMsg struct {
	id  string
	err error
}

func (detailMsg) feed() {}
func (openedMsg) feed() {}

func (f *feed) add(at time.Time, kind, text string) *entry {
	e := &entry{at: at, kind: kind, text: text}
	f.entries = append(f.entries, e)
	if len(f.entries) > feedCap {
		f.drop(f.entries[:len(f.entries)-feedCap])
		f.entries = f.entries[len(f.entries)-feedCap:]
	}
	return e
}

// drop forgets the items of entries that leave the feed, so a later event
// of such an item adds a new line instead of changing one no longer shown.
func (f *feed) drop(gone []*entry) {
	for k, e := range f.items {
		if slices.Contains(gone, e) {
			delete(f.items, k)
		}
	}
}

// observe takes a message that state has applied, and adds a line for each
// change it brings. It returns the command that follows a Session or reads
// its conversation, else nil.
func (m *model) observe(raw []byte) tea.Cmd {
	var ev feedEvent
	if json.Unmarshal(raw, &ev) != nil {
		return nil
	}
	f, now := &m.fd, m.now()
	switch ev.Type {
	case "snapshot":
		f.sessions = map[string]sessionInfo{}
		for _, s := range ev.Sessions {
			f.sessions[s.ID] = s
		}
	case "session":
		var s sessionInfo
		if json.Unmarshal(ev.Session, &s) == nil && s.ID != "" {
			if f.sessions == nil {
				f.sessions = map[string]sessionInfo{}
			}
			f.sessions[s.ID] = s
		}
	case "closed":
		var id string
		if json.Unmarshal(ev.Session, &id) == nil {
			delete(f.sessions, id)
		}
	case "item", "chunk", "reset":
		m.conversation(now, ev)
		return nil
	}
	if m.st.launch == "" {
		return nil // no snapshot yet
	}
	if f.started {
		m.statusLines(now)
		m.waitLines(now)
	} else {
		f.started = true
		f.statuses, f.waits = m.currentStatuses(), m.currentWaits()
	}
	if id := m.refollow(now); id != "" {
		return m.follow(id)
	}
	if ev.Type == "snapshot" && f.following != "" {
		// A new connection, for the Session followed now: what it said
		// before the connection opened comes only from its Detail.
		return m.fetch(f.following)
	}
	return nil
}

func statusKey(st autopilot.Status) string { return st.Project + "\n" + st.Feature }

func (m *model) currentStatuses() map[string]autopilot.Status {
	out := map[string]autopilot.Status{}
	for _, st := range m.st.nowStatuses() {
		out[statusKey(st)] = st
	}
	return out
}

func (m *model) currentWaits() map[string]wait {
	out := map[string]wait{}
	for _, w := range m.st.waits() {
		out[w.key] = w
	}
	return out
}

// statusLines adds a line for each Now Feature whose Autopilot status
// changed. A change to waiting gets none: its wait gets one.
func (m *model) statusLines(now time.Time) {
	f, next := &m.fd, m.currentStatuses()
	for _, st := range m.st.nowStatuses() {
		old, had := f.statuses[statusKey(st)]
		if had && old.Kind == st.Kind && old.Skill == st.Skill && old.Ticket == st.Ticket && old.Session == st.Session {
			continue
		}
		if st.Kind == autopilot.StatusWaiting {
			continue
		}
		line := mark[st.Kind] + " " + m.featureName(st) + " " + string(st.Kind)
		switch st.Kind {
		case autopilot.StatusRunning, autopilot.StatusFailed:
			line += " " + short(st)
		}
		if st.Kind == autopilot.StatusFailed && st.Error != "" {
			line += ": " + flat(st.Error)
		}
		f.add(now, entryStatus, line)
	}
	f.statuses = next
}

// featureName is the Feature as the summary names it: with its Project's
// name when Autopilot is on in several.
func (m *model) featureName(st autopilot.Status) string {
	if m.autopilotProjects() > 1 {
		return m.st.projectName(st.Project) + " #" + st.Feature
	}
	return "#" + st.Feature
}

// waitLines adds a line for each wait that started and each that ended.
func (m *model) waitLines(now time.Time) {
	f, next := &m.fd, m.currentWaits()
	for _, w := range m.st.waits() {
		if _, had := f.waits[w.key]; !had {
			f.add(now, entryWait, mark[autopilot.StatusWaiting]+" "+strings.ToUpper(w.kind)+" "+w.title+" · "+w.where)
		}
	}
	// In the order they started, so the lines don't depend on the map's.
	var ended []wait
	for key, w := range f.waits {
		if _, still := next[key]; !still {
			ended = append(ended, w)
		}
	}
	slices.SortFunc(ended, func(a, b wait) int { return cmp.Or(a.since.Compare(b.since), strings.Compare(a.key, b.key)) })
	for _, w := range ended {
		after := ""
		if !w.since.IsZero() {
			after = " after " + duration(now.Sub(w.since))
		}
		f.add(now, entryEnded, fmt.Sprintf("✓ %s ended%s · %s · %s", strings.ToUpper(w.kind), after, w.title, w.where))
	}
	f.waits = next
}

// refollow picks the Session to follow: the one the user picked while it
// runs or waits, else the one followed now while it does, else the first
// that does. It returns that Session when it changed, so the client asks
// /ws for its conversation.
func (m *model) refollow(now time.Time) string {
	f := &m.fd
	all := m.st.followable()
	next := ""
	for _, want := range []string{f.picked, f.following} {
		for _, st := range all {
			if next == "" && want != "" && st.Session == want {
				next = want
			}
		}
	}
	if next != f.picked {
		// The picked Session's turn ended: when it runs again later, it
		// doesn't take the feed from the one followed then.
		f.picked = ""
	}
	if next == "" && len(all) > 0 {
		next = all[0].Session
	}
	if next == f.following {
		return ""
	}
	if f.following != "" && next == "" {
		f.add(now, entryFollow, "→ "+m.sessionName(f.following)+" ended; no Autopilot Session runs")
	}
	f.following, f.items, f.followLine, f.seq = next, nil, nil, 0
	if next == "" {
		return ""
	}
	f.followLine = f.add(now, entryFollow, "→ following "+m.sessionName(next)+m.followedStep(next))
	return next
}

// sessionName is "Session <title>", else "Session <id>".
func (m *model) sessionName(id string) string {
	if s, ok := m.fd.sessions[id]; ok && s.Title != "" {
		return "Session " + s.Title
	}
	return "Session " + id
}

// followedStep is " · <Feature> /<skill> #<ticket>" of Session id's
// Autopilot status.
func (m *model) followedStep(id string) string {
	for _, st := range m.st.followable() {
		if st.Session == id {
			return " · " + m.featureName(st) + " " + short(st)
		}
	}
	return ""
}

// switchFollow follows the next Session that runs or waits, after the one
// followed now, and returns it; "" when there is no other.
func (m *model) switchFollow() string {
	all := m.st.followable()
	if len(all) < 2 {
		m.fd.add(m.now(), entryFollow, "→ no other Autopilot Session runs")
		return ""
	}
	i := 0
	for j, st := range all {
		if st.Session == m.fd.following {
			i = j + 1
		}
	}
	m.fd.picked = all[i%len(all)].Session
	return m.refollow(m.now())
}

// feedKey acts on the feed's keys: tab follows the next Session, f hides
// or shows the Session's lines, o opens it in the browser.
func (m *model) feedKey(key string) tea.Cmd {
	switch key {
	case "tab":
		return m.follow(m.switchFollow())
	case "f":
		m.fd.hidden = !m.fd.hidden
	case "o":
		return m.openFollowed()
	}
	return nil
}

// follow asks /ws for Session id's conversation; "" changes nothing. The
// client connects again for it, and the snapshot of that connection
// fetches what the Session said before (observe). When /ws already sends
// that Session's events, it fetches that at once.
func (m *model) follow(id string) tea.Cmd {
	if id == "" {
		return nil
	}
	if m.subscribe != nil && m.subscribe(id) {
		return nil
	}
	return m.fetch(id)
}

// fetch reads Session id's conversation, for detailMsg.
func (m *model) fetch(id string) tea.Cmd {
	get := m.detail
	if get == nil {
		return nil
	}
	return func() tea.Msg {
		d, err := get(id)
		return detailMsg{id: id, detail: d, err: err}
	}
}

// seedLines is how many lines of a Session's conversation the feed shows
// from before it followed it.
const seedLines = 8

// feedUpdate takes the answer of a command the feed started.
func (m *model) feedUpdate(msg feedMsg) {
	f, now := &m.fd, m.now()
	switch msg := msg.(type) {
	case openedMsg:
		if msg.err != nil {
			f.add(now, entryFollow, "→ could not open "+m.sessionName(msg.id)+": "+msg.err.Error())
			return
		}
		f.add(now, entryFollow, "→ opened "+m.sessionName(msg.id)+" in the browser")
	case detailMsg:
		if msg.id != f.following || msg.err != nil {
			return // followed another meanwhile, or none to show: the live lines go on
		}
		m.seed(now, msg.detail)
	}
}

// seed puts the last lines of the followed Session's conversation, as its
// Detail holds it, among the Session's lines in the feed, in the
// conversation's order: each before the first line of a later item, else
// after the Session's last line, else after the line that says the feed
// follows it. After a reconnect, what the Session said meanwhile so goes
// after its older lines. A line the feed has already changes only when the
// Detail is newer.
func (m *model) seed(now time.Time, d session.Detail) {
	f := &m.fd
	if f.items == nil {
		f.items = map[itemKey]*entry{}
	}
	// The item index of each line the feed has of the Session.
	index := map[*entry]int{}
	for k, e := range f.items {
		if k.session == f.following {
			index[e] = k.index
		}
	}
	type freshLine struct {
		i int
		e *entry
	}
	var fresh []freshLine
	shown := 0
	for i := len(d.Transcript) - 1; i >= 0 && shown < seedLines; i-- {
		line := itemLine(d.Transcript[i])
		if line == "" {
			continue
		}
		shown++
		k := itemKey{f.following, i}
		if e := f.items[k]; e != nil {
			if e.seq <= d.Seq {
				e.text, e.agent, e.seq = line, d.Transcript[i].Text, d.Seq
			}
			continue
		}
		e := &entry{at: now, kind: entrySession, text: line, agent: d.Transcript[i].Text, seq: d.Seq}
		f.items[k] = e
		fresh = append([]freshLine{{i, e}}, fresh...)
	}
	f.seq = max(f.seq, d.Seq)
	base := slices.Index(f.entries, f.followLine) + 1 // 0 when the follow line left the feed
	for _, fr := range fresh {
		at, last := -1, -1
		for j := base; j < len(f.entries) && at < 0; j++ {
			switch i, ok := index[f.entries[j]]; {
			case !ok:
			case i > fr.i:
				at = j
			default:
				last = j
			}
		}
		switch {
		case at >= 0:
		case last >= 0:
			at = last + 1
		case base > 0:
			at = base
		default:
			at = len(f.entries)
		}
		f.entries = slices.Insert(f.entries, at, fr.e)
		index[fr.e] = fr.i
	}
	if len(f.entries) > feedCap {
		f.drop(f.entries[:len(f.entries)-feedCap])
		f.entries = f.entries[len(f.entries)-feedCap:]
	}
}

// openFollowed opens the followed Session in the browser (o), off the
// Bubble Tea goroutine: the browser can take seconds to start.
func (m *model) openFollowed() tea.Cmd {
	id, open := m.fd.following, m.open
	if id == "" {
		m.fd.add(m.now(), entryFollow, "→ no Session to open")
		return nil
	}
	if open == nil {
		return nil
	}
	return func() tea.Msg { return openedMsg{id: id, err: open(id)} }
}

// conversation applies an item, chunk or reset event of the followed
// Session; /ws sends no other's, and one sent before a switch is dropped,
// as is one the fetched Detail holds already.
func (m *model) conversation(now time.Time, ev feedEvent) {
	f := &m.fd
	var id string
	if json.Unmarshal(ev.Session, &id) != nil || id == "" || id != f.following || ev.Seq != 0 && ev.Seq <= f.seq {
		return
	}
	if f.items == nil {
		f.items = map[itemKey]*entry{}
	}
	k := itemKey{id, ev.Index}
	switch ev.Type {
	case "reset":
		clear(f.items) // the conversation starts over; its lines stay
	case "chunk":
		e := f.items[k]
		if e == nil {
			e = f.add(now, entrySession, "")
			f.items[k] = e
		}
		// The line shows the text's start, cut to the window's width: past
		// agentCap a chunk changes nothing shown, and flattening the whole
		// text on each chunk would cost O(n²) on a long message.
		if len(e.agent) < agentCap {
			e.agent += ev.Text
			e.text = itemLine(session.Item{Type: "agent", Text: e.agent})
		}
		e.seq = ev.Seq
	case "item":
		if ev.Item == nil {
			return
		}
		line := itemLine(*ev.Item)
		if line == "" {
			return
		}
		e := f.items[k]
		if e == nil {
			e = f.add(now, entrySession, line)
			f.items[k] = e
		}
		e.text, e.agent, e.seq = line, ev.Item.Text, ev.Seq
	}
}

// agentCap is how much of an Agent's text the feed keeps of a message it
// gets in chunks: more than any terminal line shows.
const agentCap = 4096

// itemLine is one item of a conversation in the feed: a tool call with its
// status, the Agent's text, or fh's prompt. A permission request gets
// none: the wait it starts has its own line.
func itemLine(it session.Item) string {
	switch it.Type {
	case "tool":
		if it.Tool == nil {
			return ""
		}
		return "  " + toolMark(it.Tool.Status) + " " + toolText(it.Tool)
	case "agent":
		return "  » " + flat(it.Text)
	case "user":
		return "  › " + flat(it.Text)
	case "notice":
		return "  · " + flat(it.Text)
	}
	return ""
}

func toolMark(status string) string {
	switch status {
	case "completed":
		return "✓"
	case "failed":
		return "✗"
	}
	return "…"
}

// toolText is the tool call's kind and title, the kind left out when the
// title starts with it ("Read login.go").
func toolText(t *session.Tool) string {
	title := flat(t.Title)
	if t.Kind != "" && !strings.HasPrefix(strings.ToLower(title), strings.ToLower(t.Kind)) {
		return t.Kind + " " + title
	}
	return title
}

// flat is s on one line.
func flat(s string) string { return strings.Join(strings.Fields(s), " ") }

// feedLines is the feed in at most room lines: a blank line, a rule that
// says what it follows, then the newest entries that fit.
func (m *model) feedLines(room int) []string {
	if room < 3 {
		return nil
	}
	f := &m.fd
	what := "no Autopilot Session runs"
	if f.following != "" {
		what = "following " + m.sessionName(f.following)
		if f.hidden {
			what += " · hidden"
		}
	}
	title := "── FEED · " + what + " "
	out := []string{"", dim.Render(title + strings.Repeat("─", max(0, m.w-lipgloss.Width(title))))}
	var shown []*entry
	for _, e := range f.entries {
		if f.hidden && e.kind == entrySession {
			continue
		}
		shown = append(shown, e)
	}
	if len(shown) == 0 {
		return append(out, dim.Render("Nothing happened since the window opened."))
	}
	shown = shown[max(0, len(shown)-(room-len(out))):]
	layout := "15:04:05"
	if m.w < 60 {
		layout = "15:04"
	}
	for _, e := range shown {
		style := lipgloss.NewStyle()
		switch e.kind {
		case entryWait:
			style = waiting
		case entryEnded:
			style = good
		case entrySession:
			style = dim
		}
		out = append(out, dim.Render(e.at.Format(layout))+" "+style.Render(e.text))
	}
	return out
}
