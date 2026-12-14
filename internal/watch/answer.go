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

	"github.com/philipsahli/fullharness/internal/app"
	"github.com/philipsahli/fullharness/internal/autopilot"
	"github.com/philipsahli/fullharness/internal/tracker"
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
	// reopen: fh can reopen that Session (session.Summary.CanReopen).
	reopen bool
	// pr is the PR to merge, or the one that conflicts with main.
	pr int
	// head is the commit the PR item names: Merge merges only that one,
	// as the app's Merge dialog merges only the commit it showed.
	head string
	// mergeHold is the PR item's pr.merge: behind or updated while fh
	// offers no Merge.
	mergeHold string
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
	// done names the answer in what the item says after it.
	done string
	ask  int
	// question heads the note or the confirm.
	question string
	// send sends the answer. warn is fh's word on a part that failed
	// after the answer itself went through, such as a Ticket close after
	// a merge.
	send func(api fhAPI, t target, note string) (warn string, err error)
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
		// Behind main or updated, fh answers a merge with 409.
		if t.head == "" || t.mergeHold == tracker.MergeBehind || t.mergeHold == tracker.MergeUpdated {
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
			stopPoint("y", "[y] approve", "approve", "/api/autopilot/approve", false, ""),
			stopPoint("r", "[r] reject", "reject", "/api/autopilot/reject", false, "Why reject? fh posts this on the Spec:"),
		}
	case autopilot.ReasonScreenshot:
		return []action{
			stopPoint("g", "[g] looks good", "looks good", "/api/autopilot/looks-good", true, ""),
			stopPoint("c", "[c] request changes", "request changes", "/api/autopilot/request-changes", true,
				"What to change? fh posts this on the PR for the Agent:"),
		}
	case autopilot.ReasonConflicts:
		if t.pr == 0 {
			return nil // no Conflicts with main item names the PR yet
		}
		return []action{{key: "x", hint: "[x] ask the Agent to fix", done: "ask the Agent to fix", send: func(api fhAPI, t target, _ string) (string, error) {
			return "", api.call(http.MethodPost, "/api/prs/fix-conflicts", map[string]any{"project": t.project, "number": t.pr}, nil)
		}}}
	case autopilot.ReasonExited:
		if t.session == "" || !t.reopen {
			return nil
		}
		// The Session's Reopen: its Agent starts again in the same
		// Worktree, and Autopilot counts the turn as running.
		return []action{{key: "R", hint: "[R]eopen the Session", done: "reopen", send: func(api fhAPI, t target, _ string) (string, error) {
			return "", api.call(http.MethodPost, "/api/sessions/"+url.PathEscape(t.session)+"/reopen", nil, nil)
		}}}
	}
	return nil
}

// stopPoint is an answer at an Autopilot Stop point: a POST of project and
// feature, with the ticket when withTicket, and the note when question
// asks for one.
func stopPoint(key, hint, done, path string, withTicket bool, question string) action {
	a := action{key: key, hint: hint, done: done, question: question}
	if question != "" {
		a.ask = askNote
	}
	a.send = func(api fhAPI, t target, note string) (string, error) {
		body := map[string]string{"project": t.project, "feature": t.feature}
		if withTicket {
			body["ticket"] = t.ticket
		}
		if question != "" {
			body["note"] = note
		}
		return "", api.call(http.MethodPost, path, body, nil)
	}
	return a
}

func choice(key, hint, c string) action {
	return action{key: key, hint: hint, done: c, send: func(api fhAPI, t target, _ string) (string, error) {
		return "", api.call(http.MethodPost, "/api/inbox/"+url.PathEscape(t.request)+"/answer", map[string]string{"choice": c}, nil)
	}}
}

// merge reads the repo's merge method the way the app's Merge dialog
// does, then merges the head commit the confirm showed. fh refuses when
// the PR has moved on since. A failed Ticket close leaves the PR merged
// and comes back as a warning, as in the dialog.
func merge(api fhAPI, t target, _ string) (string, error) {
	var view struct {
		Method string `json:"method"`
	}
	q := url.Values{"project": {t.project}, "number": {strconv.Itoa(t.pr)}}
	if err := api.call(http.MethodGet, "/api/prs/merge?"+q.Encode(), nil, &view); err != nil {
		return "", err
	}
	var out struct {
		CloseError *string `json:"closeError"`
	}
	if err := api.call(http.MethodPost, "/api/prs/merge", map[string]any{"project": t.project, "number": t.pr,
		"head": t.head, "method": view.Method, "closeTicket": t.closeTicket}, &out); err != nil {
		return "", err
	}
	if out.CloseError != nil {
		return "#" + t.ticket + " stays open: closing it failed: " + *out.CloseError, nil
	}
	return "", nil
}

func shortHead(h string) string {
	if len(h) > 7 {
		return h[:7]
	}
	return h
}

// oneLine is s on one line: gh's messages come with line breaks, and an
// item line has room for one.
func oneLine(s string) string { return strings.Join(strings.Fields(s), " ") }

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
	if out != nil && len(b) > 0 {
		return json.Unmarshal(b, out)
	}
	return nil
}

// answers is the window's answer state. Only the Bubble Tea goroutine
// touches it.
type answers struct {
	// sel is the key of the selected wait. none: it went, and nothing is
	// selected until ↑ or ↓, so a key never answers a wait the user
	// didn't pick.
	sel  string
	none bool
	// prompt is the open note or confirm, nil when none is open.
	prompt *prompt
	// status is what came of the answer to each listed wait, by its key.
	status map[string]answerStatus
	// note is the error of an answer whose wait went meanwhile; it shows
	// under the block until the next key.
	note string
}

// How an answer stands.
const (
	answerSending = iota
	answerTaken   // fh took it; its wait is about to go
	answerFailed
)

type answerStatus struct {
	state int
	done  string // the action's name for the answer
	// text is fh's error, or for a taken answer the part after it that
	// failed; on one line.
	text string
	// at is when fh took it; since is the wait's start then. A taken
	// answer locks the wait's keys for answerLock, or until a new wait
	// starts under the same key (a later since, newWait): fh lists a wait
	// for a moment after its answer, and a second merge must not go out.
	at, since time.Time
	title     string
}

// answerLock is how long a taken answer locks its wait's keys.
const answerLock = 30 * time.Second

// prompt is an open note or confirm. w is the wait as the item showed it
// when the prompt opened: the answer names that, not a later version (a
// merge sends the head commit the confirm showed).
type prompt struct {
	w    wait
	act  action
	text string // the note typed so far
	// gone: fh no longer lists the wait. The prompt stays and takes no
	// key but Esc, so the next key can't answer another wait.
	gone bool
}

// answeredMsg is fh's answer to one key.
type answeredMsg struct {
	wait string
	warn string
	err  error
}

// selected is the index of the selected wait in ws, -1 when none is.
func (m *model) selected(ws []wait) int {
	if m.ans.none {
		return -1
	}
	if m.ans.sel == "" && len(ws) > 0 {
		return 0 // before the first snapshot fixed the selection
	}
	for i, w := range ws {
		if w.key == m.ans.sel {
			return i
		}
	}
	return -1
}

// trackWaits follows the waits after a message from fh: it keeps the
// selection on its wait or drops it, marks an open prompt's wait gone,
// and forgets the answers of waits no longer listed, keeping an error
// in the note.
func (m *model) trackWaits() {
	ws := m.st.waits()
	listed := map[string]wait{}
	for _, w := range ws {
		listed[w.key] = w
	}
	switch _, ok := listed[m.ans.sel]; {
	case m.ans.sel == "" && !m.ans.none && len(ws) > 0:
		m.ans.sel = ws[0].key
	case m.ans.sel != "" && !ok:
		m.ans.sel, m.ans.none = "", true
	}
	if p := m.ans.prompt; p != nil {
		if _, ok := listed[p.w.key]; !ok {
			p.gone = true
		}
	}
	for k, st := range m.ans.status {
		if _, ok := listed[k]; ok || st.state == answerSending {
			continue // a sending answer's error comes later (answered)
		}
		if st.state == answerFailed {
			m.ans.note = "✗ " + st.title + ": " + st.text
		}
		delete(m.ans.status, k)
	}
}

// locked reports whether w's keys wait for an earlier answer.
func (m *model) locked(w wait) bool {
	st, ok := m.ans.status[w.key]
	switch {
	case !ok:
		return false
	case st.state == answerSending:
		return true
	case st.state == answerTaken:
		return !newWait(st, w) && m.now().Sub(st.at) < answerLock
	}
	return false
}

// newWait reports whether w, listed under the key of an answer fh took,
// is a wait that started after it: its start is later. A start that
// becomes unknown, or moves for the same wait (a merge item falling back
// to its Merge Stop point's start), is no new wait.
func newWait(st answerStatus, w wait) bool {
	return !st.since.IsZero() && w.since.After(st.since)
}

// answerKey handles k when it is an answer key, a move of the selection,
// or a key for an open prompt. handled is false for any other key.
func (m *model) answerKey(k tea.KeyMsg) (cmd tea.Cmd, handled bool) {
	if k.Type == tea.KeyCtrlC {
		return nil, false
	}
	m.ans.note = ""
	if m.ans.prompt != nil {
		return m.promptKey(k), true
	}
	ws := m.st.waits()
	if len(ws) == 0 {
		return nil, false
	}
	i := m.selected(ws)
	switch k.String() {
	case "down", "j":
		m.ans.sel, m.ans.none = ws[min(i+1, len(ws)-1)].key, false
		return nil, true
	case "up", "k":
		m.ans.sel, m.ans.none = ws[max(i-1, 0)].key, false
		return nil, true
	}
	if i < 0 {
		return nil, false
	}
	w := ws[i]
	for _, a := range actions(w) {
		if a.key != k.String() {
			continue
		}
		if m.locked(w) {
			return nil, true
		}
		if a.ask != askNothing {
			m.ans.prompt = &prompt{w: w, act: a}
			return nil, true
		}
		return m.send(w, a, ""), true
	}
	return nil, false
}

// promptKey is k while a prompt is open.
func (m *model) promptKey(k tea.KeyMsg) tea.Cmd {
	p := m.ans.prompt
	if p.gone {
		if k.Type == tea.KeyEsc {
			m.ans.prompt = nil
		}
		return nil
	}
	if p.act.ask == askConfirm {
		m.ans.prompt = nil
		if k.String() == "y" || k.String() == "Y" {
			return m.send(p.w, p.act, "")
		}
		return nil // N, Esc or any other key: no
	}
	switch k.Type {
	case tea.KeyEsc:
		m.ans.prompt = nil
	case tea.KeyEnter:
		if note := strings.TrimSpace(p.text); note != "" {
			m.ans.prompt = nil
			return m.send(p.w, p.act, note)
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

// send marks w as answered and sends the answer in the background, for w
// as it was when the user pressed the key.
func (m *model) send(w wait, a action, note string) tea.Cmd {
	if m.ans.status == nil {
		m.ans.status = map[string]answerStatus{}
	}
	m.ans.status[w.key] = answerStatus{state: answerSending, done: a.done, since: w.since, title: w.title}
	api := m.api
	return func() tea.Msg {
		warn, err := a.send(api, w.to, note)
		return answeredMsg{wait: w.key, warn: warn, err: err}
	}
}

// answered shows fh's answer on the wait, or under the block when the
// wait went meanwhile and the answer is an error.
func (m *model) answered(msg answeredMsg) {
	st, ok := m.ans.status[msg.wait]
	if !ok {
		return
	}
	st.state, st.at = answerTaken, m.now()
	switch {
	case msg.err != nil:
		st.state, st.text = answerFailed, oneLine(msg.err.Error())
	case msg.warn != "":
		st.text = oneLine(msg.warn)
	}
	m.ans.status[msg.wait] = st
	m.trackWaits() // the wait may have gone while the answer was on its way
}

// line is what the item says about its answer; bad marks it red.
func (st answerStatus) line() (text string, bad bool) {
	switch {
	case st.state == answerSending:
		return "sending " + st.done + "…", false
	case st.state == answerFailed:
		return "✗ " + st.text, true
	case st.text != "":
		return "! " + st.done + " went through, but " + st.text, true
	}
	return "✓ " + st.done + ": fh took it", false
}
