package app

import (
	"encoding/json"
	"net/http"
	"net/url"
	"strings"

	"github.com/philipsahli/fullharness/internal/server"
)

// registerExternalRoute lets fh's own window open a link outside itself
// (ADR 0011): a webview follows no link that asks for a new tab. Every fh
// serves it, the CLI too, because the window also shows an fh that was
// started from a terminal. A browser tab never calls it; the browser opens
// such links.
func registerExternalRoute(srv *server.Server, open func(url string) error) {
	srv.Handle("POST /api/open-external", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			URL string `json:"url"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.URL == "" {
			server.WriteError(w, http.StatusBadRequest, `send {"url": "…"}`)
			return
		}
		if !opensExternally(req.URL) {
			server.WriteError(w, http.StatusBadRequest, "fh opens only http, https and vscode://file/ links")
			return
		}
		if err := open(req.URL); err != nil {
			server.WriteError(w, http.StatusInternalServerError, "could not open the link: "+err.Error())
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
}

// opensExternally is true for the links the UI itself renders as links
// (web/src/LinkOrText.tsx): web URLs, and vscode://file/, which opens a file
// in VS Code. Anything else stays unopened: the URL goes to the system's
// `open`, which would start whatever app a scheme such as file: or another
// vscode:// path names.
func opensExternally(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil {
		return false
	}
	switch strings.ToLower(u.Scheme) {
	case "http", "https":
		return u.Host != ""
	case "vscode":
		return u.Host == "file"
	}
	return false
}
