package watch

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"github.com/philipsahli/fullharness/internal/app"
	"github.com/philipsahli/fullharness/internal/autopilot"
)

// The answer keys of the Waiting for you block (#708). Each key calls the
// route the app's button calls, with the same body; fh does the rest and
// its next /ws message drops the wait. An error from fh shows on the item.

// target is what the routes that answer a wait need to name it.
type target struct {
	request string // a permission request's Inbox item
	always  bool   // the Agent offers Always allow
	project string
	feature string
	ticket  string
	reason  autopilot.Reason // a Stop point's
	session string           // the Session a Stop point waits in
	// pr is the PR to merge, or the one that conflicts with main.
	pr int
	// head is the commit the PR item names: Merge merges only that one,
	// as the app's Merge dialog merges only the commit it showed.
	head string
	// closeTicket: the PR item offers Also close, which the app's Merge
	// dialog ticks at first.
	closeTicket bool
}

// How an action asks before it sends.
const (
	askNothing = iota
	askNote    // a note typed inline: Enter sends, Esc cancels
	askConfirm // y/N: only y sends
)

// action is one answer key of a wait.
type action struct {
	key  string
	hint string // the key in the item's key line
	// done is what the item says once fh took the answer.
	done string
	ask  int
	// question heads the note or the confirm.
	question string
	send     func(api fhAPI, t target, note string) error
}

// actions are the answer keys of w. A Stop point that needs a message to
// its Session (an Agent asking, stuck or unsure, Stuck after rework) has
// none: the user answers it in the app.
func actions(w wait) []action {
	t := w.to
	switch w.kind {
	case waitPermission:
		out := []action{choice("a", "[a]llow", "allow"), choice("d", "[d]eny", "deny")}
		if t.always {
			out = append(out, choice("A", "[A]lways", "always"))
		}
		return out
	case waitMerge:
		if t.head == "" {
			return nil
		}
		q := fmt.Sprintf("Merge PR #%d at %s", t.pr, shortHead(t.head))
		if t.closeTicket {
			q += " and close #" + t.ticket
		}
		return []action{{key: "m", hint: "[m]erge (y/N)", done: "merge", ask: askConfirm, question: q + "? y/N", send: merge}}
	}
	switch t.reason {
	case autopilot.ReasonSpecApproval:
		return []action{
			{key: "y", hint: "[y] approve", done: "approve", send: func(api fhAPI, t target, _ string) error {
				return api.call(http.MethodPost, "/api/autopilot/approve", map[string]string{"project": t.project, "feature": t.feature}, nil)
			}},
			{key: "r", hint: "[r] reject", done: "reject", ask: askNote, question: "Why reject? fh posts this on the Spec:",
				send: func(api fhAPI, t target, note string) error {
					return api.call(http.MethodPost, "/api/autopilot/reject", map[string]string{"project": t.project, "feature": t.feature, "note": note}, nil)
				}},
		}
	case autopilot.ReasonScreenshot:
		return []action{
			{key: "g", hint: "[g] looks good", done: "looks good", send: func(api fhAPI, t target, _ string) error {
				return api.call(http.MethodPost, "/api/autopilot/looks-good", map[string]string{"project": t.project, "feature": t.feature, "ticket": t.ticket}, nil)
			}},
			{key: "c", hint: "[c] request changes", done: "request changes", ask: askNote, question: "What to change? fh posts this on the PR for the Agent:",
				send: func(api fhAPI, t target, note string) error {
					return api.call(http.MethodPost, "/api/autopilot/request-changes",
						map[string]string{"project": t.project, "feature": t.feature, "ticket": t.ticket, "note": note}, nil)
				}},
		}
	case autopilot.ReasonConflicts:
		if t.pr == 0 {
			return nil // no Conflicts with main item names the PR yet
		}
		return []action{{key: "x", hint: "[x] ask the Agent to fix", done: "ask the Agent to fix", send: func(api fhAPI, t target, _ string) error {
			return api.call(http.MethodPost, "/api/prs/fix-conflicts", map[string]any{"project": t.project, "number": t.pr}, nil)
		}}}
	case autopilot.ReasonExited:
		if t.session == "" {
			return nil
		}
		// Resume is the Session's Reopen: its Agent starts again in the
		// same Worktree, and Autopilot counts the turn as running.
		return []action{{key: "R", hint: "[R]esume the Session", done: "resume", send: func(api fhAPI, t target, _ string) error {
			return api.call(http.MethodPost, "/api/sessions/"+url.PathEscape(t.session)+"/reopen", nil, nil)
		}}}
	}
	return nil
}

func choice(key, hint, c string) action {
	return action{key: key, hint: hint, done: c, send: func(api fhAPI, t target, _ string) error {
		return api.call(http.MethodPost, "/api/inbox/"+url.PathEscape(t.request)+"/answer", map[string]string{"choice": c}, nil)
	}}
}

// merge reads the repo's merge method the way the app's Merge dialog
// does, then merges the head commit the PR item named. fh refuses when
// the PR has moved on since.
func merge(api fhAPI, t target, _ string) error {
	var view struct {
		Method string `json:"method"`
	}
	q := url.Values{"project": {t.project}, "number": {strconv.Itoa(t.pr)}}
	if err := api.call(http.MethodGet, "/api/prs/merge?"+q.Encode(), nil, &view); err != nil {
		return err
	}
	return api.call(http.MethodPost, "/api/prs/merge", map[string]any{"project": t.project, "number": t.pr,
		"head": t.head, "method": view.Method, "closeTicket": t.closeTicket}, nil)
}

func shortHead(h string) string {
	if len(h) > 7 {
		return h[:7]
	}
	return h
}

// fhAPI sends answers to the fh that find names, with the launch token in
// the Bearer header, reading launch.json each time: an fh that restarted
// has a new port and token.
type fhAPI struct {
	find func() (app.Launch, bool)
}

// answerTimeout bounds one answer: a merge waits on gh.
const answerTimeout = 2 * time.Minute

// call sends body as JSON and decodes the answer into out, if not nil.
// An answer of 300 or more is an error with fh's message.
func (a fhAPI) call(method, path string, body, out any) error {
	if a.find == nil {
		return errNotRunning
	}
	ep, ok := a.find()
	if !ok {
		return errNotRunning
	}
	var rd io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return err
		}
		rd = bytes.NewReader(b)
	}
	req, err := http.NewRequest(method, fmt.Sprintf("http://127.0.0.1:%d%s", ep.Port, path), rd)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+ep.Token)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	c := http.Client{Timeout: answerTimeout}
	resp, err := c.Do(req)
	if err != nil {
		return errors.New("fh didn't answer: " + err.Error())
	}
	defer func() { _ = resp.Body.Close() }() // the body is read below
	b, err := io.ReadAll(resp.Body)
	if err != nil {
		return err
	}
	if resp.StatusCode >= 300 {
		var e struct {
			Error string `json:"error"`
		}
		if json.Unmarshal(b, &e) == nil && e.Error != "" {
			return errors.New(e.Error)
		}
		return errors.New("fh answered " + resp.Status)
	}
	if out != nil {
		return json.Unmarshal(b, out)
	}
	return nil
}

// answers is the window's answer state. Only the Bubble Tea goroutine
// touches it.
type answers struct {
	// sel is the key of the selected wait; empty or gone selects the
	// first.
	sel string
	// prompt is the open note or confirm, nil when none is open.
	prompt *prompt
	// status is what each answered wait says under it, by the wait's key:
	// the answer on its way, taken, or fh's error.
	status map[string]string
}

type prompt struct {
	wait string // the wait's key
	act  action
	text string // the note typed so far
}

// answeredMsg is fh's answer to one key.
type answeredMsg struct {
	wait string
	done string
	err  error
}

// selected is the index of the selected wait in ws, 0 when none is.
func (m *model) selected(ws []wait) int {
	for i, w := range ws {
		if w.key == m.ans.sel {
			return i
		}
	}
	return 0
}

// answerKey handles k when it is an answer key, a move of the selection,
// or typing in an open prompt. handled is false for any other key.
func (m *model) answerKey(k tea.KeyMsg) (cmd tea.Cmd, handled bool) {
	if k.Type == tea.KeyCtrlC {
		return nil, false
	}
	ws := m.st.waits()
	if p := m.ans.prompt; p != nil {
		i := m.selected(ws)
		if len(ws) == 0 || ws[i].key != p.wait {
			m.ans.prompt = nil // its wait is gone
		} else {
			return m.promptKey(k, ws[i]), true
		}
	}
	if len(ws) == 0 {
		return nil, false
	}
	i := m.selected(ws)
	switch k.String() {
	case "down", "j":
		m.ans.sel = ws[min(i+1, len(ws)-1)].key
		return nil, true
	case "up", "k":
		m.ans.sel = ws[max(i-1, 0)].key
		return nil, true
	}
	for _, a := range actions(ws[i]) {
		if a.key != k.String() {
			continue
		}
		m.ans.sel = ws[i].key
		if s, ok := m.ans.status[ws[i].key]; ok && !strings.HasPrefix(s, "✗") {
			// Sent, or taken and fh hasn't dropped the wait yet: a second
			// key would answer twice, e.g. merge twice. After an error the
			// user can try again.
			return nil, true
		}
		if a.ask != askNothing {
			m.ans.prompt = &prompt{wait: ws[i].key, act: a}
			return nil, true
		}
		return m.send(ws[i], a, ""), true
	}
	return nil, false
}

// promptKey is k while a prompt is open on w.
func (m *model) promptKey(k tea.KeyMsg, w wait) tea.Cmd {
	p := m.ans.prompt
	if p.act.ask == askConfirm {
		m.ans.prompt = nil
		if k.String() == "y" || k.String() == "Y" {
			return m.send(w, p.act, "")
		}
		return nil // N, Esc or any other key: no
	}
	switch k.Type {
	case tea.KeyEsc:
		m.ans.prompt = nil
	case tea.KeyEnter:
		if note := strings.TrimSpace(p.text); note != "" {
			m.ans.prompt = nil
			return m.send(w, p.act, note)
		}
	case tea.KeyBackspace:
		if r := []rune(p.text); len(r) > 0 {
			p.text = string(r[:len(r)-1])
		}
	case tea.KeySpace:
		p.text += " "
	case tea.KeyRunes:
		p.text += string(k.Runes)
	}
	return nil
}

// send marks w as answered and sends the answer in the background.
func (m *model) send(w wait, a action, note string) tea.Cmd {
	if m.ans.status == nil {
		m.ans.status = map[string]string{}
	}
	m.ans.status[w.key] = "sending " + a.done + "…"
	api, t := m.api, w.to
	return func() tea.Msg {
		return answeredMsg{wait: w.key, done: a.done, err: a.send(api, t, note)}
	}
}

// answered shows fh's answer on the wait, if it is still listed.
func (m *model) answered(msg answeredMsg) {
	if _, ok := m.ans.status[msg.wait]; !ok {
		return // fh's /ws message dropped the wait first
	}
	if msg.err != nil {
		m.ans.status[msg.wait] = "✗ " + msg.err.Error()
		return
	}
	m.ans.status[msg.wait] = "✓ " + msg.done + ": fh took it"
}

// forgetGone drops the answers of waits fh no longer lists, so a wait that
// comes back later, such as Approve spec after a revision, starts clean.
func (m *model) forgetGone() {
	listed := map[string]bool{}
	for _, w := range m.st.waits() {
		listed[w.key] = true
	}
	for k := range m.ans.status {
		if !listed[k] {
			delete(m.ans.status, k)
		}
	}
	if m.ans.prompt != nil && !listed[m.ans.prompt.wait] {
		m.ans.prompt = nil
	}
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
	return sel
}

var keyStyle = lipgloss.NewStyle().Foreground(lipgloss.Color("6"))

// itemLines is wait w in the Waiting for you block: its kind and waited
// time, its title, where it waits, then its keys, or the open prompt when
// it is selected, and what came of an answer.
func (m *model) itemLines(now time.Time, w wait, selected bool) []string {
	bar := waiting.Render("┃ ")
	if selected {
		bar = keyStyle.Render("▌ ")
	}
	out := []string{
		bar + bold.Render(strings.ToUpper(w.kind)) + " · waited " + duration(now.Sub(w.since)),
		bar + w.title,
		bar + dim.Render(w.where),
	}
	if p := m.ans.prompt; selected && p != nil && p.wait == w.key {
		if p.act.ask == askConfirm {
			return append(out, bar+bold.Render(p.act.question))
		}
		return append(out, bar+p.act.question, bar+"> "+p.text+"▏", bar+dim.Render("enter sends · esc cancels"))
	}
	var hints []string
	for _, a := range actions(w) {
		hints = append(hints, a.hint)
	}
	switch {
	case len(hints) > 0:
		out = append(out, bar+keyStyle.Render(strings.Join(hints, "  ")))
	case w.kind == waitStop && w.to.session != "":
		out = append(out, bar+dim.Render("answer in the app: the Session waits for your message"))
	default:
		out = append(out, bar+dim.Render("answer in the app"))
	}
	if s, ok := m.ans.status[w.key]; ok {
		st := dim
		if strings.HasPrefix(s, "✗") {
			st = alert
		}
		out = append(out, bar+st.Render(s))
	}
	return out
}
