package app

import (
	"log/slog"
	"net/http"

	"github.com/philipsahli/fullharness/internal/server"
)

// logAbout names, on the action line of the request w answers, the Project
// (by path, as the other fh.log lines name it) and the PR or issue the
// action was about (#476). Call it once the request is decoded, so a
// refused action names them too. more holds names and numbers only, never
// text the user typed.
func logAbout(w http.ResponseWriter, project string, more ...slog.Attr) {
	server.LogAttrs(w, append([]slog.Attr{slog.String("project", project)}, more...)...)
}
