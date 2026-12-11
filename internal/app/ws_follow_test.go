package app_test

import (
	"net/http"
	"testing"

	"github.com/coder/websocket"
)

// A /ws client can follow one Session (#709): with ?session=<id> it gets
// the conversation events (item, chunk, reset) of that Session only, and
// every other event as before. fh watch follows one Autopilot Session this
// way instead of receiving every Session's stream. A tab of the web UI
// sends no such parameter and gets every Session's events, as before.

func TestAClientFollowingOneSessionGetsNoConversationEventsOfAnother(t *testing.T) {
	t.Parallel()
	dir := agentDir(t, script{"default": []any{
		map[string]any{"tool": map[string]any{"id": "t1", "title": "ls", "kind": "execute", "status": "pending"}},
		map[string]any{"toolUpdate": map[string]any{"id": "t1", "status": "completed"}},
		map[string]any{"say": "Listed "},
		map[string]any{"say": "the files."},
	}})
	f := startFhWith(t, appOptions(dir))
	c, tab, followed, repo := newSessionIn(t, f, "")
	other := f.startSession(c, map[string]any{"project": repo, "branch": "other", "agent": "claude"})
	waitState(t, tab, other, "idle")

	follower, status, err := f.dialWSPathWith(noRedirectClient(t), "", "/ws?session="+followed,
		http.Header{"Authorization": {"Bearer " + launchToken(t, dir)}})
	if err != nil {
		t.Fatalf("dial /ws?session=: status %d, %v", status, err)
	}
	if ev := readEvent(t, follower); ev["type"] != "snapshot" {
		t.Fatalf("first event %v, want a snapshot", ev["type"])
	}
	web := f.connectTab(c)

	for _, id := range []string{followed, other} {
		f.post(c, "/api/sessions/"+id+"/prompt", map[string]string{"text": "list"})
		waitTurn(t, tab, id)
	}

	// Each Session's turn ends after its items were sent, so once the
	// client saw both turns end it has had every event it would get.
	got := map[string]map[string]int{"follower": {}, "web": {}}
	for name, conn := range map[string]*websocket.Conn{"follower": follower, "web": web} {
		ended := map[string]bool{}
		for !ended[followed] || !ended[other] {
			ev := nextEvent(t, conn, waitBudget)
			if ev == nil {
				t.Fatalf("%s: the turns never ended (conversation events %v)", name, got[name])
			}
			switch ev["type"] {
			case "item", "chunk", "reset":
				id, _ := ev["session"].(string)
				got[name][id]++
			case "session":
				s, _ := ev["session"].(map[string]any)
				if id, _ := s["id"].(string); s["state"] == "waiting" && s["waiting"] == "turn" {
					ended[id] = true
				}
			}
		}
	}
	if got["follower"][followed] == 0 || got["follower"][other] != 0 {
		t.Errorf("the follower got conversation events %v, want some of %s and none of %s", got["follower"], followed, other)
	}
	if got["web"][followed] == 0 || got["web"][other] == 0 {
		t.Errorf("the web tab got conversation events %v, want both Sessions'", got["web"])
	}
}
