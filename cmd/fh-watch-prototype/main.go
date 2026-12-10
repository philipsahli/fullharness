// PROTOTYPE for Spec #705 — throwaway, never merge. Three variants of the Watch window, switch with ←/→.
//
// Run: go run ./cmd/fh-watch-prototype [--dir ~/.config/fullharness]
//
// It reads the running fh read-only: GET /api/state once, then the /ws
// events. It sends no POST: every answer key only names the request it
// would send. When no fh runs, it rebuilds the state from fh.log and
// state.json instead (offline mode), so the layouts can still be judged.
package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
	"github.com/coder/websocket"
)

type launchInfo struct {
	PID   int    `json:"pid"`
	Port  int    `json:"port"`
	Token string `json:"token"`
}

func readLaunch(dir string) (launchInfo, error) {
	var li launchInfo
	b, err := os.ReadFile(filepath.Join(dir, "launch.json"))
	if err != nil {
		return li, err
	}
	if err := json.Unmarshal(b, &li); err != nil {
		return li, err
	}
	if li.Port == 0 || li.Token == "" {
		return li, errors.New("launch.json has no port or token")
	}
	return li, nil
}

// client talks to fh. It has GET only, on purpose: the prototype must not
// change the state of the user's live fh.
type client struct {
	dir string
	li  launchInfo
	hc  *http.Client
}

func (c *client) base() string   { return fmt.Sprintf("http://127.0.0.1:%d", c.li.Port) }
func (c *client) origin() string { return c.base() } // fh allows its own origin on /ws

func (c *client) get(path string, v any) error {
	sep := "?"
	if strings.Contains(path, "?") {
		sep = "&"
	}
	resp, err := c.hc.Get(c.base() + path + sep + "token=" + c.li.Token)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("GET %s: %s", path, resp.Status)
	}
	return json.NewDecoder(resp.Body).Decode(v)
}

type evMsg struct {
	ev wsEvent
	at time.Time
}
type connMsg struct {
	ok   bool
	note string
}
type detailMsg Detail
type titlesMsg map[string]string

// follow reads /ws until ctx ends, reconnecting after each drop. The first
// message on each connection is a snapshot, so a reconnect needs no extra
// GET /api/state.
func (c *client) follow(ctx context.Context, send func(tea.Msg)) {
	for ctx.Err() == nil {
		if li, err := readLaunch(c.dir); err == nil {
			c.li = li // fh may have restarted on another port or token
		}
		err := c.readWS(ctx, send)
		if ctx.Err() != nil {
			return
		}
		send(connMsg{ok: false, note: "disconnected: " + shortErr(err) + " — retrying"})
		select {
		case <-ctx.Done():
			return
		case <-time.After(2 * time.Second):
		}
	}
}

func (c *client) readWS(ctx context.Context, send func(tea.Msg)) error {
	url := fmt.Sprintf("ws://127.0.0.1:%d/ws?token=%s", c.li.Port, c.li.Token)
	dctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	conn, _, err := websocket.Dial(dctx, url, &websocket.DialOptions{HTTPHeader: http.Header{"Origin": {c.origin()}}})
	cancel()
	if err != nil {
		return err
	}
	defer conn.CloseNow()
	conn.SetReadLimit(-1) // the snapshot is far over the 32 KiB default
	send(connMsg{ok: true, note: "connected"})
	for {
		_, b, err := conn.Read(ctx)
		if err != nil {
			return err
		}
		var ev wsEvent
		if json.Unmarshal(b, &ev) != nil {
			continue
		}
		send(evMsg{ev: ev, at: time.Now()})
	}
}

func (c *client) roadmapTitles() map[string]string {
	var rd struct {
		Features []struct {
			Project string `json:"project"`
			ID      string `json:"id"`
			Title   string `json:"title"`
		} `json:"features"`
	}
	out := map[string]string{}
	if c.get("/api/roadmap", &rd) != nil {
		return out
	}
	for _, f := range rd.Features {
		out[f.Project+"\n"+f.ID] = f.Title
	}
	return out
}

func shortErr(err error) string {
	if err == nil {
		return "closed"
	}
	s := err.Error()
	if len(s) > 60 {
		s = s[:60]
	}
	return s
}

// ---- offline: rebuild the state from fh.log and state.json ----

var logKV = regexp.MustCompile(`(\w+)=("(?:[^"\\]|\\.)*"|\S+)`)

func parseLogLine(line string) map[string]string {
	m := map[string]string{}
	for _, kv := range logKV.FindAllStringSubmatch(line, -1) {
		v := kv[2]
		if strings.HasPrefix(v, `"`) {
			if u, err := strconv.Unquote(v); err == nil {
				v = u
			}
		}
		m[kv[1]] = v
	}
	return m
}

// loadOffline feeds the store the same events a live fh would have sent,
// made up from fh.log lines. fh.log lacks tool titles and permission
// titles, so those read "(not in fh.log)".
func loadOffline(dir string, s *store) error {
	var disk struct {
		Sessions []struct {
			ID        string `json:"id"`
			Project   string `json:"project"`
			Title     string `json:"title"`
			Autopilot bool   `json:"autopilot"`
			Link      *Link  `json:"link"`
		} `json:"sessions"`
	}
	if b, err := os.ReadFile(filepath.Join(dir, "state.json")); err == nil {
		_ = json.Unmarshal(b, &disk)
	}
	snap := wsEvent{Type: "snapshot", Launch: "offline"}
	if b, err := os.ReadFile(filepath.Join(dir, "projects.toml")); err == nil {
		var cur *Project
		for _, l := range strings.Split(string(b), "\n") {
			l = strings.TrimSpace(l)
			switch {
			case l == "[[project]]":
				snap.Projects = append(snap.Projects, Project{})
				cur = &snap.Projects[len(snap.Projects)-1]
			case cur != nil && strings.HasPrefix(l, "path"):
				cur.Path = strings.Trim(strings.TrimSpace(strings.SplitN(l, "=", 2)[1]), `"`)
				cur.Name = base(cur.Path)
			case cur != nil && strings.HasPrefix(l, "autopilot"):
				cur.Autopilot = strings.Contains(l, "true")
			}
		}
	}
	sums := map[string]Summary{}
	for _, x := range disk.Sessions {
		sums[x.ID] = Summary{ID: x.ID, Project: x.Project, Title: x.Title, Autopilot: x.Autopilot, Link: x.Link, State: "exited"}
		snap.Sessions = append(snap.Sessions, sums[x.ID])
	}
	f, err := os.Open(filepath.Join(dir, "fh.log"))
	if err != nil {
		return err
	}
	defer f.Close()
	var t0 time.Time
	first := true
	statuses := map[string]Status{}
	var inbox []InboxItem
	toolIdx := map[string]int{}
	n := 0
	sendStatuses := func(at time.Time) {
		list := make([]Status, 0, len(statuses))
		for _, st := range statuses {
			list = append(list, st)
		}
		sort.Slice(list, func(i, j int) bool { return skey(list[i]) < skey(list[j]) })
		s.apply(wsEvent{Type: "autopilot", Statuses: list}, at)
	}
	setSession := func(id, state string, at time.Time) {
		sum, ok := sums[id]
		if !ok {
			sum = Summary{ID: id, Title: "(not in state.json)", Autopilot: true}
		}
		sum.State, sum.Since = state, at
		sums[id] = sum
		raw, _ := json.Marshal(sum)
		s.apply(wsEvent{Type: "session", Session: raw}, at)
	}
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 1<<20), 1<<20)
	for sc.Scan() {
		m := parseLogLine(sc.Text())
		at, err := time.Parse(time.RFC3339Nano, m["time"])
		if err != nil {
			continue
		}
		if first {
			s.apply(snap, at)
			first = false
			t0 = at
		}
		_ = t0
		id := m["session"]
		switch m["msg"] {
		case "fh started":
			s.add(at, "info", "fh started %s", m["version"])
			statuses = map[string]Status{}
			inbox = nil
			sendStatuses(at)
			s.apply(wsEvent{Type: "inbox", Inbox: []InboxItem{}}, at)
		case "autopilot status":
			st := Status{Project: m["project"], Feature: m["feature"], Kind: m["kind"], Skill: m["skill"], Ticket: m["ticket"],
				Reason: m["reason"], Session: id, Error: m["error"], Since: at}
			if st.Reason == "merge-waits" {
				st.Why = Why{Reason: st.Reason, Ticket: st.Ticket}
				st.PR, _ = strconv.Atoi(m["pr"])
			}
			statuses[skey(st)] = st
			sendStatuses(at)
		case "permission asked":
			n++
			inbox = append(inbox, InboxItem{Type: "permission", ID: fmt.Sprintf("log-%d", n), Session: id,
				SessionTitle: sums[id].Title, Project: sums[id].Project, Kind: m["kind"],
				Title: m["kind"] + " (title not in fh.log)", CreatedAt: at})
			s.apply(wsEvent{Type: "inbox", Inbox: append([]InboxItem{}, inbox...)}, at)
			setSession(id, "waiting", at)
		case "permission answered":
			for i, it := range inbox {
				if it.Session == id {
					inbox = append(inbox[:i:i], inbox[i+1:]...)
					break
				}
			}
			s.apply(wsEvent{Type: "inbox", Inbox: append([]InboxItem{}, inbox...)}, at)
			setSession(id, "working", at)
		case "session ready", "turn ended":
			setSession(id, "idle", at)
		case "turn started":
			setSession(id, "working", at)
		case "session exited":
			var keep []InboxItem
			for _, it := range inbox {
				if it.Session != id {
					keep = append(keep, it)
				}
			}
			inbox = keep
			s.apply(wsEvent{Type: "inbox", Inbox: append([]InboxItem{}, inbox...)}, at)
			setSession(id, "exited", at)
		case "tool call":
			toolIdx[id]++
			raw, _ := json.Marshal(id)
			s.apply(wsEvent{Type: "item", Session: raw, Index: toolIdx[id],
				Item: &Item{Type: "tool", Tool: &Tool{Kind: m["kind"], Status: m["status"], Title: "(args not in fh.log)"}}}, at)
		}
	}
	return sc.Err()
}

// ---- main ----

func main() {
	home, _ := os.UserHomeDir()
	dir := flag.String("dir", filepath.Join(home, ".config", "fullharness"), "fh's data dir (launch.json, fh.log)")
	dump := flag.Bool("dump", false, "render the three variants from one snapshot into --dump-dir and exit")
	dumpDir := flag.String("dump-dir", ".fh/scratch", "where --dump writes variant-<X>.txt")
	dumpWait := flag.Duration("dump-wait", 0, "with --dump on a live fh: follow /ws this long before rendering")
	offline := flag.Bool("offline", false, "don't contact fh; rebuild from fh.log")
	flag.Parse()

	st, cl := connect(*dir, *offline)
	if *dump {
		if err := runDump(st, cl, *dumpDir, *dumpWait); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		return
	}
	m := &model{st: st, cl: cl, w: 80, h: 24, variant: 0}
	p := tea.NewProgram(m, tea.WithAltScreen())
	if cl != nil {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		go cl.follow(ctx, p.Send)
		go func() { p.Send(titlesMsg(cl.roadmapTitles())) }()
	}
	if _, err := p.Run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

// connect returns a store filled from the live fh (with a client), or from
// fh.log when no fh answers (client nil).
func connect(dir string, offline bool) (*store, *client) {
	if !offline {
		if li, err := readLaunch(dir); err == nil {
			cl := &client{dir: dir, li: li, hc: &http.Client{Timeout: 10 * time.Second}}
			var snap wsEvent
			if err := cl.get("/api/state", &snap); err == nil {
				st := newStore(fmt.Sprintf("live :%d", li.Port))
				snap.Type = "snapshot"
				st.apply(snap, time.Now())
				st.connected = true
				return st, cl
			}
		}
	}
	st := newStore("OFFLINE: fh not running, rebuilt from fh.log")
	if err := loadOffline(dir, st); err != nil {
		st.connNote = "fh.log: " + err.Error()
	}
	return st, nil
}

func runDump(st *store, cl *client, dir string, wait time.Duration) error {
	if cl != nil {
		st.titles = cl.roadmapTitles()
		if wait > 0 {
			ctx, cancel := context.WithTimeout(context.Background(), wait)
			msgs := make(chan tea.Msg, 1024)
			go cl.follow(ctx, func(m tea.Msg) {
				select {
				case msgs <- m:
				default:
				}
			})
		loop:
			for {
				select {
				case <-ctx.Done():
					break loop
				case msg := <-msgs:
					switch e := msg.(type) {
					case evMsg:
						st.apply(e.ev, e.at)
						fmt.Fprintf(os.Stderr, "%s /ws %s\n", e.at.Format("15:04:05"), e.ev.Type)
					case connMsg:
						st.connected, st.connNote = e.ok, e.note
						fmt.Fprintf(os.Stderr, "%s /ws %s\n", time.Now().Format("15:04:05"), e.note)
					}
				}
			}
			cancel()
		}
		for _, id := range st.followable() {
			var d Detail
			if cl.get("/api/sessions/"+id, &d) == nil {
				st.setDetail(d)
			}
			break
		}
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	for _, size := range [][2]int{{80, 24}, {60, 20}} {
		for v := range variants {
			m := &model{st: st, cl: cl, w: size[0], h: size[1], variant: v}
			name := fmt.Sprintf("variant-%c.txt", 'A'+v)
			if size[0] != 80 {
				name = fmt.Sprintf("variant-%c-%dx%d.txt", 'A'+v, size[0], size[1])
			}
			path := filepath.Join(dir, name)
			if err := os.WriteFile(path, []byte(ansi.Strip(m.View())+"\n"), 0o644); err != nil {
				return err
			}
			fmt.Println(path)
		}
	}
	return nil
}
