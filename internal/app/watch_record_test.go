package app_test

import (
	"bytes"
	"context"
	"encoding/json"
	"flag"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/philipsahli/fullharness/internal/session"
)

// recordWatch is a file to write the /ws messages of an Autopilot run to,
// for the golden files of fh watch's feed (internal/watch/testdata);
// feed-sessions.json next to it gets each Autopilot Session's Detail. The
// fixtures are recorded from a real fh, not written by hand:
//
//	go test ./internal/app/ -run TestRecordWatchFeed -args -record-watch=$PWD/internal/watch/testdata/feed.jsonl
var recordWatch = flag.String("record-watch", "", "write the /ws messages of TestRecordWatchFeed to this file")

// recordCandidates is a file to write the /ws messages of a Project that
// waits at Roadmap candidates (#702) to, for the Watch window's golden
// file of that Stop point:
//
//	go test ./internal/app/ -run TestRecordWatchCandidates -args -record-watch-candidates=$PWD/internal/watch/testdata/candidates.jsonl
var recordCandidates = flag.String("record-watch-candidates", "", "write the /ws messages of TestRecordWatchCandidates to this file")

// TestRecordWatchCandidates turns Autopilot on for a Project with nothing
// in Now and records every /ws message fh watch gets until the Project
// waits at Roadmap candidates. It runs only with -record-watch-candidates.
func TestRecordWatchCandidates(t *testing.T) {
	if *recordCandidates == "" {
		t.Skip("records only with -record-watch-candidates")
	}
	f := startAutopilotFh(t, script{"default": []any{map[string]any{"say": "ok"}}}, "asking")
	c := f.authorisedClient()
	repo := candidatesRepo(t)
	f.addProject(c, repo)

	conn, status, err := f.dialWSPathWith(noRedirectClient(t), "", "/ws",
		http.Header{"Authorization": {"Bearer " + launchToken(t, f.opts.Dir)}})
	if err != nil {
		t.Fatalf("dial /ws: status %d, %v", status, err)
	}
	f.setAutopilot(c, repo, true)

	start := time.Now()
	var out bytes.Buffer
	for waits := false; !waits; {
		ctx, cancel := context.WithTimeout(context.Background(), waitBudget)
		_, b, err := conn.Read(ctx)
		cancel()
		if err != nil {
			t.Fatalf("read /ws: %v", err)
		}
		out.Write(bytes.TrimRight(b, "\n"))
		out.WriteByte('\n')
		var ev struct {
			Type     string           `json:"type"`
			Statuses []map[string]any `json:"statuses"`
		}
		if json.Unmarshal(b, &ev) == nil && ev.Type == "autopilot" {
			for _, st := range ev.Statuses {
				waits = waits || st["reason"] == "roadmap-candidates"
			}
		}
	}
	_ = conn.Close(websocket.StatusNormalClosure, "")

	head, err := json.Marshal(map[string]any{"type": "recorded", "at": start.UTC()})
	if err != nil {
		t.Fatal(err)
	}
	b := append(append(head, '\n'), out.Bytes()...)
	b = bytes.ReplaceAll(b, []byte(filepath.Dir(repo)), []byte("/repos"))
	if err := os.WriteFile(*recordCandidates, bytes.ReplaceAll(b, []byte(f.opts.Dir), []byte("/fh")), 0o600); err != nil {
		t.Fatal(err)
	}
}

// TestRecordWatchFeed runs three Autopilot turns in two Projects, each
// with tool calls, text and a Permission request that it answers, and
// records every /ws
// message a client with the Bearer token gets, as fh watch is. It runs
// only with -record-watch.
func TestRecordWatchFeed(t *testing.T) {
	if *recordWatch == "" {
		t.Skip("records only with -record-watch")
	}
	f := startAutopilotFh(t, script{"default": []any{
		map[string]any{"tool": map[string]any{"id": "t1", "title": "Read login/issues/01-form.md", "kind": "read", "status": "pending"}},
		map[string]any{"toolUpdate": map[string]any{"id": "t1", "status": "completed"}},
		map[string]any{"say": "The Ticket asks for a login form. "},
		map[string]any{"say": "I'll add it with a test first."},
		map[string]any{"permission": map[string]any{"id": "p1", "title": "Edit web/src/Login.tsx", "kind": "edit"}},
		map[string]any{"tool": map[string]any{"id": "t2", "title": "go test ./...", "kind": "execute", "status": "pending"}},
		map[string]any{"toolUpdate": map[string]any{"id": "t2", "status": "completed"}},
		map[string]any{"say": "Opened a PR."},
	}}, "done")
	c := f.authorisedClient()
	shop := twoTicketRepo(t)
	notes := realPath(t, newRepo(t, filepath.Dir(shop), "notes"))
	scratch(t, notes, "search/spec.md", nowSpec("Search"))
	scratch(t, notes, "search/issues/01-box.md", ticket("01", "Search box", "ready-for-agent", "None"))
	f.addProject(c, shop)
	f.addProject(c, notes)

	conn, status, err := f.dialWSPathWith(noRedirectClient(t), "", "/ws",
		http.Header{"Authorization": {"Bearer " + launchToken(t, f.opts.Dir)}})
	if err != nil {
		t.Fatalf("dial /ws: status %d, %v", status, err)
	}
	f.setAutopilot(c, shop, true)
	f.setAutopilot(c, notes, true)

	start := time.Now()
	var out bytes.Buffer
	// The first two requests, one per Project, are answered only once both
	// wait, so the recording has two Autopilot Sessions at once: one to
	// follow and one to switch to.
	answered := map[string]bool{}
	var held []string
	ended := map[string]bool{}
	for len(ended) < 3 {
		ctx, cancel := context.WithTimeout(context.Background(), waitBudget)
		_, b, err := conn.Read(ctx)
		cancel()
		if err != nil {
			t.Fatalf("read /ws after %d turns: %v", len(ended), err)
		}
		out.Write(bytes.TrimRight(b, "\n")) // one message per line
		out.WriteByte('\n')
		var ev struct {
			Type    string           `json:"type"`
			Inbox   []map[string]any `json:"inbox"`
			Session json.RawMessage  `json:"session"`
		}
		if json.Unmarshal(b, &ev) != nil {
			continue
		}
		switch ev.Type {
		case "inbox":
			for _, it := range ev.Inbox {
				if id, _ := it["id"].(string); it["type"] == session.InboxPermission && !answered[id] {
					answered[id] = true
					held = append(held, id)
				}
			}
			if len(answered) < 2 {
				continue
			}
			for _, id := range held {
				if status, body := f.answer(c, id, "allow"); status != http.StatusNoContent {
					t.Fatalf("answer %s: status %d (%v)", id, status, body)
				}
			}
			held = nil
		case "session":
			var s map[string]any
			_ = json.Unmarshal(ev.Session, &s) // a session event always holds a summary
			if id, _ := s["id"].(string); s["autopilot"] == true && (s["state"] == "idle" || s["state"] == "waiting" && s["waiting"] == "turn") {
				ended[id] = true
			}
		}
	}
	_ = conn.Close(websocket.StatusNormalClosure, "") // the recording is complete; a failed close loses nothing

	// Each Session's conversation as GET /api/sessions/{id} returns it,
	// for the feed's lines from before it followed a Session.
	details := map[string]map[string]any{}
	for id := range ended {
		details[id] = f.sessionDetail(c, id)
	}
	detailsJSON, err := json.MarshalIndent(details, "", " ")
	if err != nil {
		t.Fatal(err)
	}
	head, err := json.Marshal(map[string]any{"type": "recorded", "at": start.UTC()})
	if err != nil {
		t.Fatal(err)
	}
	// The temp folders differ on each run; the fixtures name them as a
	// user's would read.
	clean := func(b []byte) []byte {
		b = bytes.ReplaceAll(b, []byte(filepath.Dir(shop)), []byte("/repos"))
		return bytes.ReplaceAll(b, []byte(f.opts.Dir), []byte("/fh"))
	}
	if err := os.WriteFile(*recordWatch, clean(append(append(head, '\n'), out.Bytes()...)), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(filepath.Dir(*recordWatch), "feed-sessions.json"), clean(detailsJSON), 0o600); err != nil {
		t.Fatal(err)
	}
}
