package watch

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"

	"github.com/philipsahli/fullharness/internal/autopilot"
)

var (
	bold    = lipgloss.NewStyle().Bold(true)
	dim     = lipgloss.NewStyle().Faint(true)
	alert   = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("1"))
	waiting = lipgloss.NewStyle().Foreground(lipgloss.Color("3"))
	good    = lipgloss.NewStyle().Foreground(lipgloss.Color("2"))
)

// footer is the window's last line.
const footer = "q quit · tab next Session · f hide it · o open it · answer in the app"

// feedMin is how many lines the feed keeps below a long Waiting for you
// block: the blank line, its rule and three entries.
const feedMin = 5

// View draws the header, the summary of the Now Features, the pinned
// Waiting for you block and the feed, each line cut to the window's width.
func (m *model) View() string {
	now := m.now()
	lines := []string{m.header(now)}
	if m.st.launch == "" {
		lines = append(lines, "", dim.Render("Waiting for fh's state…"))
	} else {
		lines = append(lines, m.summary())
		room := m.h - len(lines) - 2
		// The waits come first; the feed keeps a few lines only in a
		// window that has room for both.
		reserve := 0
		if room >= 3*feedMin {
			reserve = feedMin
		}
		waits := m.waitBlock(now, room-reserve)
		lines = append(lines, waits...)
		lines = append(lines, m.feedLines(room-len(waits))...)
	}
	lines = append(lines, "", dim.Render(footer))
	for i, l := range lines {
		lines[i] = ansi.Truncate(l, m.w, "…")
	}
	return strings.Join(lines, "\n")
}

// header says how the window stands with fh, with the clock on the right.
func (m *model) header(now time.Time) string {
	var left string
	switch m.conn.state {
	case stateConnecting:
		left = "fh watch · connecting to fh…"
	case stateConnected:
		left = "fh watch · " + good.Render(fmt.Sprintf("connected to fh on :%d", m.conn.port))
	case stateDisconnected:
		left = "fh watch · " + alert.Render("DISCONNECTED "+duration(now.Sub(m.conn.at)))
		if m.conn.err != "" {
			left += ": " + m.conn.err
		}
	case stateReconnecting:
		left = "fh watch · " + alert.Render(fmt.Sprintf("RECONNECTING, try %d", m.conn.attempt)) + " · disconnected " + duration(now.Sub(m.conn.at))
		if m.conn.err != "" {
			left += ": " + m.conn.err
		}
	}
	clock := now.Format("15:04:05")
	gap := m.w - lipgloss.Width(left) - len(clock)
	if gap < 1 {
		return left
	}
	return left + strings.Repeat(" ", gap) + clock
}

// summary is one line on the Now Features: how many wait, run and idle,
// then each that doesn't idle, with the words of its badge.
func (m *model) summary() string {
	all := m.st.nowStatuses()
	if len(all) == 0 {
		return "Now: no Feature, or Autopilot is off"
	}
	count := map[autopilot.StatusKind]int{}
	for _, st := range all {
		count[st.Kind]++
	}
	parts := []string{fmt.Sprintf("%d waiting", count[autopilot.StatusWaiting]),
		fmt.Sprintf("%d running", count[autopilot.StatusRunning]), fmt.Sprintf("%d idle", count[autopilot.StatusIdle])}
	for _, k := range []autopilot.StatusKind{autopilot.StatusFailed, autopilot.StatusDone} {
		if count[k] > 0 {
			parts = append(parts, fmt.Sprintf("%d %s", count[k], k))
		}
	}
	line := bold.Render(fmt.Sprintf("Now %d", len(all))) + ": " + strings.Join(parts, ", ")
	several := m.autopilotProjects() > 1
	// The waiting Features come last: the block below lists their waits,
	// so a narrow window cuts them first.
	var busy []string
	for _, st := range slices.Concat(byKind(all, autopilot.StatusRunning, autopilot.StatusFailed, autopilot.StatusDone), byKind(all, autopilot.StatusWaiting)) {
		ref := mark[st.Kind] + "#" + st.Feature
		if several {
			ref = mark[st.Kind] + m.st.projectName(st.Project) + "#" + st.Feature
		}
		busy = append(busy, ref+" "+short(st))
	}
	if len(busy) > 0 {
		line += " │ " + strings.Join(busy, "  ")
	}
	return line
}

// byKind is the statuses of the given kinds, in their order.
func byKind(all []autopilot.Status, kinds ...autopilot.StatusKind) []autopilot.Status {
	var out []autopilot.Status
	for _, st := range all {
		if slices.Contains(kinds, st.Kind) {
			out = append(out, st)
		}
	}
	return out
}

// mark is each Autopilot status kind's sign in the summary.
var mark = map[autopilot.StatusKind]string{
	autopilot.StatusWaiting: "◐", autopilot.StatusRunning: "●", autopilot.StatusIdle: "○",
	autopilot.StatusFailed: "✗", autopilot.StatusDone: "✓",
}

// short is a Feature that doesn't idle, in the summary: the Stop point it
// waits at, or the skill it runs or failed to start. The badge's words
// (Status.Text) are too long for one line of several Features.
func short(st autopilot.Status) string {
	switch st.Kind {
	case autopilot.StatusWaiting:
		return st.Reason.Name()
	case autopilot.StatusRunning, autopilot.StatusFailed:
		s := "/" + st.Skill
		if st.Ticket != "" {
			s += " #" + st.Ticket
		}
		return s
	}
	return string(st.Kind)
}

func (m *model) autopilotProjects() int {
	n := 0
	for _, p := range m.st.projects {
		if p.Autopilot {
			n++
		}
	}
	return n
}

// waitBlock is the Waiting for you block in at most room lines: a rule
// with the count, then three lines and a blank line per wait, oldest
// first. Waits that don't fit are counted on the last line.
func (m *model) waitBlock(now time.Time, room int) []string {
	ws := m.st.waits()
	title := fmt.Sprintf("━━ WAITING FOR YOU · %d ", len(ws))
	if m.conn.state != stateConnected {
		// Disconnected: what fh sent last, which may have changed since.
		title = fmt.Sprintf("━━ WAITING FOR YOU · %d · last known state ", len(ws))
	}
	rule := title + strings.Repeat("━", max(0, m.w-lipgloss.Width(title)))
	if len(ws) == 0 {
		return []string{dim.Render(rule), "", "Nothing waits for you."}
	}
	out := []string{waiting.Render(rule)}
	for i, w := range ws {
		need := 3
		if i > 0 {
			need++ // the blank line before it
		}
		if i < len(ws)-1 {
			need++ // keep a line for the count of the rest
		}
		if len(out)+need > room {
			out = append(out, fmt.Sprintf("… %d more waiting: open the Inbox in the app", len(ws)-i))
			break
		}
		if i > 0 {
			out = append(out, "")
		}
		bar := waiting.Render("┃ ")
		out = append(out,
			bar+bold.Render(strings.ToUpper(w.kind))+" · waited "+duration(now.Sub(w.since)),
			bar+w.title,
			bar+dim.Render(w.where))
	}
	return out
}

// duration is d as the window shows a wait: 45s, 12m, 3h36m, 2d04h.
func duration(d time.Duration) string {
	d = max(d, 0)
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
