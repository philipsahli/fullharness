package watch

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"

	"github.com/philipsahli/fullharness/internal/autopilot"
	"github.com/philipsahli/fullharness/internal/tracker"
)

var (
	bold    = lipgloss.NewStyle().Bold(true)
	dim     = lipgloss.NewStyle().Faint(true)
	alert   = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("1"))
	waiting = lipgloss.NewStyle().Foreground(lipgloss.Color("3"))
	good    = lipgloss.NewStyle().Foreground(lipgloss.Color("2"))
)

// footer is the window's last line.
const footer = "↑↓ select · keys under a wait answer it · tab Session · f hide · o open · q quit"

// feedMin is how many lines the feed keeps below a long Waiting for you
// block: the blank line, its rule and three entries.
const feedMin = 5

// View draws the header, the summary of the Now Features, the pinned
// Waiting for you block and the feed, each line cut to the window's width.
func (m *model) View() string {
	now := m.now()
	var body []string
	if m.st.launch == "" {
		body = []string{"", dim.Render("Waiting for fh's state…")}
	} else {
		body = []string{m.summary()}
		// underBlock: a prompt whose wait went, or such a wait's error.
		under := m.underBlock()
		room := m.h - 1 - len(body) - 2 - len(under)
		// The waits come first; the feed keeps a few lines only in a
		// window that has room for both.
		reserve := 0
		if room >= 3*feedMin {
			reserve = feedMin
		}
		waits := append(m.waitBlock(now, room-reserve), under...)
		body = append(body, waits...)
		body = append(body, m.feedLines(room+len(under)-len(waits))...)
	}
	lines := fit(m.header(now), body, []string{"", dim.Render(footer)}, m.h)
	for i, l := range lines {
		lines[i] = ansi.Truncate(l, m.w, "…")
	}
	return strings.Join(lines, "\n")
}

// fit is the window in at most h lines: head, body, then foot. Bubble Tea
// drops the lines over the terminal's height from the top, which would
// take the header. So fit cuts the blank line over the key line first,
// then body from the bottom up (the feed, then the waits), then the key
// line, and keeps the header and the summary longest.
func fit(head string, body, foot []string, h int) []string {
	if 1+len(body)+len(foot) > h {
		foot = foot[len(foot)-1:]
	}
	if n := h - 1 - len(foot); len(body) > n {
		if n < 1 {
			foot, n = nil, h-1
		}
		body = body[:max(n, 0)]
	}
	out := append([]string{head}, body...)
	return append(out, foot...)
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
// with the count, then each wait's lines (itemLines) and a blank line,
// oldest first. Waits that don't fit are counted on the last line.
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
	sel := m.selected(ws)
	start := m.firstShown(now, ws, sel, room)
	if start > 0 {
		out = append(out, fmt.Sprintf("… %d older waiting above", start))
	}
	for i := start; i < len(ws); i++ {
		w := ws[i]
		item := m.itemLines(now, w, i == sel)
		need := len(item)
		if i > start {
			need++ // the blank line before it
		}
		if i < len(ws)-1 {
			need++ // keep a line for the count of the rest
		}
		if len(out)+need > room {
			out = append(out, fmt.Sprintf("… %d more waiting below", len(ws)-i))
			break
		}
		if i > start {
			out = append(out, "")
		}
		out = append(out, item...)
	}
	return out
}

// firstShown is the first wait the block lists in room lines: the oldest,
// unless the selected wait would then not fit; the block starts later
// then, under a line that counts the waits above.
func (m *model) firstShown(now time.Time, ws []wait, sel, room int) int {
	for start := 0; start < sel; start++ {
		used := 1 // the rule
		if start > 0 {
			used++ // the count of the waits above
		}
		for i := start; i <= sel; i++ {
			if i > start {
				used++ // the blank line before it
			}
			used += len(m.itemLines(now, ws[i], i == sel))
		}
		if sel < len(ws)-1 {
			used++ // the count of the rest
		}
		if used <= room {
			return start
		}
	}
	return max(sel, 0)
}

var keyStyle = lipgloss.NewStyle().Foreground(lipgloss.Color("6"))

// itemLines is wait w in the Waiting for you block: its kind and waited
// time, its title, where it waits, then its keys, or the open prompt on
// it, and what came of an answer.
func (m *model) itemLines(now time.Time, w wait, selected bool) []string {
	bar := waiting.Render("┃ ")
	if selected {
		bar = keyStyle.Render("▌ ")
	}
	head := bar + bold.Render(strings.ToUpper(w.kind))
	if !w.since.IsZero() {
		head += " · waited " + duration(now.Sub(w.since))
	}
	out := []string{
		head,
		bar + w.title,
		bar + dim.Render(w.where),
	}
	if p := m.ans.prompt; p != nil && !p.gone && p.w.key == w.key {
		if p.act.ask == askConfirm {
			return append(out, bar+bold.Render(p.act.question))
		}
		return append(out, bar+p.act.question, bar+"> "+p.text+"▏", bar+dim.Render("enter sends · esc cancels"))
	}
	out = append(out, bar+m.keyLine(w))
	// "fh took it" goes with the lock: then the keys show again. A warning
	// (a merge whose Ticket close failed) stays.
	if st, ok := m.ans.status[w.key]; ok && (st.state != answerTaken || st.text != "" || m.locked(w)) {
		text, bad := st.line()
		style := dim
		if bad {
			style = alert
		}
		out = append(out, bar+style.Render(text))
	}
	return out
}

// keyLine is w's answer keys, or why it has none.
func (m *model) keyLine(w wait) string {
	var hints []string
	for _, a := range actions(w) {
		hints = append(hints, a.hint)
	}
	switch {
	case len(hints) > 0:
		return keyStyle.Render(strings.Join(hints, "  "))
	case w.kind == waitMerge && w.to.mergeHold == tracker.MergeBehind:
		return dim.Render("behind main: Update branch in the app, then merge")
	case w.kind == waitMerge && w.to.mergeHold == tracker.MergeUpdated:
		return dim.Render("branch updated: Merge comes back when the new checks pass")
	case w.to.reason == autopilot.ReasonExited:
		return dim.Render("answer in the app: fh can't reopen this Session")
	case w.kind == waitStop && w.to.session != "":
		return dim.Render("answer in the app: the Session waits for your message")
	}
	return dim.Render("answer in the app")
}

// underBlock is what shows under the Waiting for you block: a prompt
// whose wait went, or the error of an answer whose wait went.
func (m *model) underBlock() []string {
	if p := m.ans.prompt; p != nil && p.gone {
		return []string{alert.Render("The wait you were answering is gone (" + p.w.title + "): nothing was sent · esc closes")}
	}
	if m.ans.note != "" {
		return []string{alert.Render(m.ans.note)}
	}
	return nil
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
