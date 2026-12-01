package app

import (
	"fmt"
	"net/http"
	"time"

	"github.com/philipsahli/fullharness/internal/server"
)

// showWindowPath is the command a second fh launch sends to the running one.
const showWindowPath = "/api/show-window"

// registerWindowRoute lets the fh command bring the running app's window to
// the front (ADR 0011). Only an fh with a window serves it: the 404 of an fh
// started from a terminal is how the command learns that there is no window
// to show.
func registerWindowRoute(srv *server.Server, show func()) {
	srv.Handle("POST "+showWindowPath, func(w http.ResponseWriter, _ *http.Request) {
		show()
		w.WriteHeader(http.StatusNoContent)
	})
}

// ShowRunningWindow asks the fh that runs for dir to bring its window to the
// front. It reports whether that happened. False means the caller has to
// show the UI itself: no fh runs for dir, or the one that runs has no window
// (it was started from a terminal as the CLI).
func ShowRunningWindow(dir string) bool {
	li, ok := readLaunchFile(dir)
	if !ok {
		return false
	}
	origin := fmt.Sprintf("http://127.0.0.1:%d", li.Port)
	req, err := http.NewRequest(http.MethodPost, origin+showWindowPath+"?token="+li.Token, nil)
	if err != nil {
		return false
	}
	// The server accepts a command only from its own Origin.
	req.Header.Set("Origin", origin)
	c := http.Client{Timeout: 2 * time.Second}
	resp, err := c.Do(req)
	if err != nil {
		return false // a launch file left behind by an fh that no longer runs
	}
	_ = resp.Body.Close() // only the status matters
	return resp.StatusCode == http.StatusNoContent
}
