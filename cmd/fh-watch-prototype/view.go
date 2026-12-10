// PROTOTYPE for Spec #705 — throwaway, never merge. Three variants of the Watch window, switch with ←/→.

package main

import (
	"fmt"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
)

var variants = []string{"A (Stacked panes)", "B (Waiting first)", "C (Feed)"}

var (
	bold    = lipgloss.NewStyle().Bold(true)
	faint   = lipgloss.NewStyle().Faint(true)
	reverse = lipgloss.NewStyle().Reverse(true)
	yellow  = lipgloss.NewStyle().Foreground(lipgloss.Color("3"))
	green   = lipgloss.NewStyle().Foreground(lipgloss.Color("2"))
	red     = lipgloss.NewStyle().Foreground(lipgloss.Color("1"))
	cyan    = lipgloss.NewStyle().Foreground(lipgloss.Color("6"))
	selBar  = lipgloss.NewStyle().Foreground(lipgloss.Color("3")).Bold(true)
)

type tickMsg time.Time

type model struct {
	st         *store
	cl         *client
	variant    int
	w, h       int
	sel        int
	follow     string
	hideFollow bool
	footer     string
}

func (m *model) Init() tea.Cmd { return tick() }

func tick() tea.Cmd {
	return tea.Tick(time.Second, func(t time.Time) tea.Msg { return tickMsg(t) })
}

func (m *model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.w, m.h = msg.Width, msg.Height
	case tickMsg:
		return m, tick()
	case connMsg:
		repeat := msg.note == m.st.connNote
		m.st.connected, m.st.connNote = msg.ok, msg.note
		if !msg.ok && !repeat {
			m.st.add(time.Now(), "info", "%s", msg.note)
		}
	case evMsg:
		m.st.apply(msg.ev, msg.at)
	case detailMsg:
		m.st.setDetail(Detail(msg))
	case titlesMsg:
		m.st.titles = msg
	case tea.KeyMsg:
		if cmd := m.key(msg.String()); cmd != nil {
			return m, cmd
		}
	}
	return m, m.fetchFollowed()
}

// fetchFollowed asks for the followed Session's transcript once: /ws only
// sends the items that change from now on.
func (m *model) fetchFollowed() tea.Cmd {
	id := m.followed()
	if id == "" || m.cl == nil {
		return nil
	}
	t := m.st.tr[id]
	if t != nil && t.asked {
		return nil
	}
	if t == nil {
		t = &transcript{items: map[int]Item{}}
		m.st.tr[id] = t
	}
	t.asked = true
	cl := m.cl
	return func() tea.Msg {
		var d Detail
		if err := cl.get("/api/sessions/"+id, &d); err != nil {
			return connMsg{ok: true, note: "GET session: " + shortErr(err)}
		}
		return detailMsg(d)
	}
}

func (m *model) key(k string) tea.Cmd {
	waits := m.st.waits()
	switch k {
	case "q", "ctrl+c":
		return tea.Quit
	case "right", "l":
		m.variant = (m.variant + 1) % len(variants)
	case "left", "h":
		m.variant = (m.variant + len(variants) - 1) % len(variants)
	case "1", "2", "3":
		m.variant = int(k[0] - '1')
	case "down", "j":
		if m.sel < len(waits)-1 {
			m.sel++
		}
	case "up", "k":
		if m.sel > 0 {
			m.sel--
		}
	case "f":
		m.hideFollow = !m.hideFollow
	case "tab":
		ids := m.st.followable()
		cur := m.followed()
		for i, id := range ids {
			if id == cur {
				m.follow = ids[(i+1)%len(ids)]
				m.footer = "following " + m.follow
				return m.fetchFollowed()
			}
		}
	case "o":
		id := m.followed()
		if m.sel < len(waits) && waits[m.sel].Session != "" {
			id = waits[m.sel].Session
		}
		m.footer = "would open Session " + id + " in the app (stub)"
	default:
		if m.sel < len(waits) {
			if req, ok := waits[m.sel].stub[k]; ok {
				m.footer = "would " + req + " — sent nothing"
				return nil
			}
		}
		m.footer = fmt.Sprintf("no action on %q here", k)
	}
	return nil
}

func (m *model) followed() string {
	ids := m.st.followable()
	for _, id := range ids {
		if id == m.follow {
			return id
		}
	}
	if len(ids) > 0 {
		return ids[0]
	}
	return ""
}

func (m *model) View() string {
	w, h := m.w, m.h
	if w < 20 || h < 6 {
		return "window too small"
	}
	if m.sel >= len(m.st.waits()) {
		m.sel = max(0, len(m.st.waits())-1)
	}
	var body []string
	switch m.variant {
	case 0:
		body = m.viewA(w, h-2)
	case 1:
		body = m.viewB(w, h-2)
	default:
		body = m.viewC(w, h-2)
	}
	body = fit(body, w, h-2)
	foot := m.footer
	if foot == "" {
		foot = "↑↓ select · answer keys act on the selected item · tab/f follow · o open"
	}
	body = append(body, faint.Render(cut(foot, w)))
	bar := fmt.Sprintf(" ◀ %s ▶ · q quit · keys are stubs ", variants[m.variant])
	body = append(body, reverse.Render(pad(cut(bar, w), w)))
	return strings.Join(body, "\n")
}

// ---- shared bits ----

func (m *model) header(w int) string {
	conn := green.Render("●") + " " + m.st.source
	if m.cl == nil {
		conn = yellow.Render("◌ " + m.st.source)
	} else if !m.st.connected {
		conn = red.Render("● " + m.st.connNote)
	}
	right := time.Now().Format("15:04:05")
	return row(bold.Render("fh watch")+" · "+conn, faint.Render(right), w)
}

func kindStyle(kind string) lipgloss.Style {
	switch kind {
	case "waiting":
		return yellow
	case "running":
		return green
	case "failed":
		return red
	default:
		return faint
	}
}

func kindIcon(kind string) string {
	switch kind {
	case "waiting":
		return "◐"
	case "running":
		return "●"
	case "failed":
		return "✗"
	case "done":
		return "✓"
	default:
		return "○"
	}
}

func reasonShort(st Status) string {
	r := st.Reason
	if st.Why.Ticket != "" && r == "merge-waits" {
		r += " #" + st.Why.Ticket
	}
	if st.Error != "" {
		r += ": " + st.Error
	}
	return r
}

func (m *model) statusLine(st Status, w int) string {
	ses := ""
	if st.Session != "" {
		ses = short(st.Session)
	}
	tool := ""
	if st.Kind == "running" && st.Tool != "" {
		tool = " ⏵ " + flat(st.Tool)
	}
	left := fmt.Sprintf("%-5s %s %-8s %-15s %-4s %s%s", "#"+st.Feature, kindIcon(st.Kind), st.Kind, stepText(st), ses, reasonShort(st), tool)
	return row(kindStyle(st.Kind).Render(cut(left, w-8)), dur(time.Since(m.st.since(st))), w)
}

func waitLabel(k string) string {
	switch k {
	case "permission":
		return "PERMISSION"
	case "stop":
		return "STOP POINT"
	case "merge":
		return "MERGE"
	default:
		return "PR"
	}
}

// ---- A: Stacked panes ----

func (m *model) viewA(w, h int) []string {
	out := []string{m.header(w)}
	sts := m.st.nowStatuses()
	waits := m.st.waits()
	out = append(out, bold.Render(fmt.Sprintf("STATUS · %d Now Features", len(sts))))
	// Room: header 2, waiting header 1, follow header 1 + ≥3 lines.
	followMin := 4
	if m.hideFollow {
		followMin = 0
	}
	waitRows := len(waits)
	if waitRows == 0 {
		waitRows = 1
	}
	if m.sel < len(waits) {
		waitRows++ // the keys line under the selected item
	}
	statusRoom := h - 2 - 1 - followMin - min(waitRows, 4)
	n := min(len(sts), max(1, statusRoom))
	for _, st := range sts[:n] {
		out = append(out, " "+m.statusLine(st, w-1))
	}
	if len(sts) > n {
		out = append(out, faint.Render(fmt.Sprintf(" +%d more", len(sts)-n)))
	}
	if len(sts) == 0 {
		out = append(out, faint.Render(" no Now Feature with Autopilot on"))
	}
	out = append(out, bold.Render(fmt.Sprintf("WAITING FOR YOU · %d", len(waits))))
	waitRoom := h - len(out) - followMin
	var wl []string
	for i, it := range waits {
		mark, st := "  ", lipgloss.NewStyle()
		if i == m.sel {
			mark, st = selBar.Render("▸ "), bold
		}
		left := fmt.Sprintf("%d %-10s %s", i+1, waitLabel(it.Kind), it.Title)
		wl = append(wl, row(mark+st.Render(cut(left, w-10)), yellow.Render(dur(time.Since(it.Since))), w))
		if i == m.sel {
			wl = append(wl, "    "+faint.Render(cut(it.Detail, w/2))+"  "+cyan.Render(it.Keys))
		}
	}
	if len(waits) == 0 {
		wl = append(wl, green.Render(" nothing waits on you"))
	}
	if len(wl) > waitRoom {
		// keep the selected item in view
		start := 0
		for i := 0; i < len(wl); i++ {
			if strings.Contains(wl[i], "▸") {
				start = max(0, i-waitRoom+2)
			}
		}
		wl = wl[start:min(len(wl), start+waitRoom)]
	}
	out = append(out, wl...)
	if m.hideFollow {
		return out
	}
	id := m.followed()
	room := h - len(out) - 1
	hdr := "FOLLOW · no Autopilot Session runs"
	if id != "" {
		sum := m.st.sessions[id]
		hdr = fmt.Sprintf("FOLLOW %s · %s · %s", short(id), sum.State, sum.Title)
	}
	out = append(out, row(bold.Render(cut(hdr, w-14)), faint.Render("tab · f hide"), w))
	for _, l := range m.st.followLines(id, room) {
		out = append(out, " "+cut(l, w-1))
	}
	return out
}

// ---- B: Waiting first ----

func (m *model) viewB(w, h int) []string {
	sts := m.st.nowStatuses()
	waits := m.st.waits()
	count := map[string]int{}
	for _, st := range sts {
		count[st.Kind]++
	}
	sum := fmt.Sprintf("Now %d: %s %d waiting  %s %d running  %s %d idle", len(sts),
		yellow.Render("◐"), count["waiting"], green.Render("●"), count["running"], faint.Render("○"), count["idle"]+count["done"])
	if count["failed"] > 0 {
		sum += fmt.Sprintf("  %s %d failed", red.Render("✗"), count["failed"])
	}
	out := []string{m.header(w), sum}
	// htop-style chips, up to 2 lines.
	var chips []string
	for _, st := range sts {
		r := st.Reason
		if st.Kind == "running" {
			r = st.Skill
		}
		chips = append(chips, kindStyle(st.Kind).Render(fmt.Sprintf("#%s %s%s %s", st.Feature, kindIcon(st.Kind), r, dur(time.Since(m.st.since(st))))))
	}
	out = append(out, wrapChips(chips, w, 2)...)
	// "now:" line
	now := faint.Render("now: nothing runs")
	if id := m.followed(); id != "" {
		s := m.st.sessions[id]
		what := s.Tool
		if t, ok := m.st.lastTool(id); ok && what == "" {
			what = statusMark(t.Status) + " " + toolText(&t)
		}
		if what == "" {
			what = s.State
		}
		now = cyan.Render("now: ") + short(id) + " " + flat(what) + faint.Render(" · "+dur(time.Since(s.Since)))
	}
	out = append(out, cut(now, w))
	out = append(out, bold.Render(pad(fmt.Sprintf("━━ WAITING FOR YOU · %d ", len(waits)), w, '━')))
	room := h - len(out)
	if len(waits) == 0 {
		for i := 0; i < room/2-1; i++ {
			out = append(out, "")
		}
		out = append(out, green.Render(center("✓ Nothing waits on you", w)))
		return out
	}
	// Big blocks (4 lines + gap) while they fit, then one line each.
	for i, it := range waits {
		left := h - len(out)
		bar := faint.Render("│ ")
		if i == m.sel {
			bar = selBar.Render("┃ ")
		}
		remaining := len(waits) - i
		if left >= 5+(remaining-1) || (i == m.sel && left >= 4) {
			head := fmt.Sprintf("%d  %s · waited %s", i+1, waitLabel(it.Kind), dur(time.Since(it.Since)))
			out = append(out, bar+yellow.Bold(true).Render(cut(head, w-2)))
			out = append(out, bar+bold.Render(cut(it.Title, w-4)))
			out = append(out, bar+faint.Render(cut(it.Detail, w-4)))
			out = append(out, bar+cyan.Render(cut(it.Keys, w-4)))
			if len(out) < h {
				out = append(out, "")
			}
			continue
		}
		if left <= 0 {
			break
		}
		if left == 1 && remaining > 1 {
			out = append(out, faint.Render(fmt.Sprintf("  … %d more (↓)", remaining)))
			break
		}
		out = append(out, bar+cut(fmt.Sprintf("%d %s %s · %s", i+1, waitLabel(it.Kind), it.Title, dur(time.Since(it.Since))), w-2))
	}
	return out
}

// ---- C: Feed ----

func (m *model) viewC(w, h int) []string {
	waits := m.st.waits()
	out := []string{m.header(w)}
	pinMax := max(2, h/2-1)
	out = append(out, yellow.Bold(true).Render(fmt.Sprintf("▌WAITING ON YOU · %d", len(waits))))
	if len(waits) == 0 {
		out = append(out, green.Render("▌ nothing"))
	}
	for i, it := range waits {
		if i >= pinMax {
			out = append(out, yellow.Render(fmt.Sprintf("▌ +%d more", len(waits)-i)))
			break
		}
		mark := "▌ "
		if i == m.sel {
			mark = "▌▸"
		}
		keys := strings.NewReplacer("[", "", "]", "").Replace(it.Keys)
		left := fmt.Sprintf("%s%6s  %s %s", mark, dur(time.Since(it.Since)), strings.ToLower(waitLabel(it.Kind)), it.Title)
		line := row(yellow.Render(cut(left, w-len(keys)-2)), cyan.Render(keys), w)
		if lipgloss.Width(left)+len(keys)+2 > w {
			line = yellow.Render(cut(left, w))
		}
		out = append(out, line)
	}
	out = append(out, faint.Render(pad(fmt.Sprintf("── feed · %d events · newest last ", len(m.st.feed)), w, '─')))
	room := h - len(out)
	feed := m.st.feed
	if len(feed) > room {
		feed = feed[len(feed)-room:]
	}
	day := time.Now().Format("2006-01-02")
	for _, e := range feed {
		ts := e.At.Format("15:04:05")
		if e.At.Format("2006-01-02") != day {
			ts = e.At.Format("01-02 15:04")
		}
		if w < 70 {
			ts = e.At.Format("15:04")
		}
		st := lipgloss.NewStyle()
		switch e.Kind {
		case "wait":
			st = yellow
		case "done":
			st = green
		case "tool":
			st = faint
		case "info":
			st = cyan
		}
		out = append(out, faint.Render(ts)+" "+st.Render(cut(e.Text, w-len(ts)-1)))
	}
	return out
}

// ---- layout helpers ----

func cut(s string, w int) string {
	if w <= 0 {
		return ""
	}
	return ansi.Truncate(s, w, "…")
}

func pad(s string, w int, fill ...rune) string {
	f := " "
	if len(fill) > 0 {
		f = string(fill[0])
	}
	if d := w - lipgloss.Width(s); d > 0 {
		return s + strings.Repeat(f, d)
	}
	return s
}

func center(s string, w int) string {
	d := (w - lipgloss.Width(s)) / 2
	if d < 0 {
		d = 0
	}
	return strings.Repeat(" ", d) + s
}

// row puts right at the right edge, cutting left to make room.
func row(left, right string, w int) string {
	rw := lipgloss.Width(right)
	left = cut(left, w-rw-1)
	gap := w - lipgloss.Width(left) - rw
	if gap < 1 {
		gap = 1
	}
	return left + strings.Repeat(" ", gap) + right
}

func fit(lines []string, w, h int) []string {
	out := make([]string, 0, h)
	for _, l := range lines {
		if len(out) == h {
			break
		}
		out = append(out, cut(l, w))
	}
	for len(out) < h {
		out = append(out, "")
	}
	return out
}

func wrapChips(chips []string, w, maxLines int) []string {
	var lines []string
	cur := ""
	for i, c := range chips {
		sep := ""
		if cur != "" {
			sep = "  "
		}
		if lipgloss.Width(cur)+len(sep)+lipgloss.Width(c) > w {
			lines = append(lines, cur)
			cur = ""
			sep = ""
			if len(lines) == maxLines {
				lines[maxLines-1] = cut(lines[maxLines-1], w-8) + faint.Render(fmt.Sprintf(" +%d", len(chips)-i))
				return lines
			}
		}
		cur += sep + c
	}
	if cur != "" {
		lines = append(lines, cur)
	}
	return lines
}
