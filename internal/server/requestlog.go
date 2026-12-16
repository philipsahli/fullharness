package server

import (
	"context"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"time"
)

// viewingRoute fires on every tab focus, so it is logged like a read.
const viewingRoute = "POST /api/sessions/{id}/viewing"

// recorder remembers what a handler answered, for the request's log line.
type recorder struct {
	http.ResponseWriter
	status  int
	message string      // the error message of the answer, if it had one
	attrs   []slog.Attr // what the handler said the request was about (LogAttrs)
}

// LogAttrs adds attrs to the log line of the request w answers: the
// Project, PR or issue an action was about (#476), so `grep project=…`
// finds it. A key set again replaces the earlier value. Pass names and
// numbers only, never text the user typed: the line must not hold it.
func LogAttrs(w http.ResponseWriter, attrs ...slog.Attr) {
	rec, ok := w.(*recorder)
	if !ok {
		return
	}
	for _, a := range attrs {
		i := slices.IndexFunc(rec.attrs, func(b slog.Attr) bool { return b.Key == a.Key })
		if i < 0 {
			rec.attrs = append(rec.attrs, a)
		} else {
			rec.attrs[i] = a
		}
	}
}

func (rec *recorder) WriteHeader(status int) {
	if rec.status == 0 {
		rec.status = status
	}
	rec.ResponseWriter.WriteHeader(status)
}

func (rec *recorder) Write(p []byte) (int, error) {
	if rec.status == 0 {
		rec.status = http.StatusOK
	}
	return rec.ResponseWriter.Write(p)
}

// Unwrap lets the WebSocket upgrade find the connection to take over and
// http.ResponseController find the flusher (Quit flushes its answer).
func (rec *recorder) Unwrap() http.ResponseWriter { return rec.ResponseWriter }

// logRequests writes one line per request once it is answered (#475, ADR
// 0022). A POST is something the user or an Agent did in fh: its line is
// "action" at Info. Reads are "request" at Debug. A 5xx answer is Error
// whatever the method.
//
// The line names the route by its pattern and never holds the query string
// or the body: the query can carry the token, the body the user's text.
func (s *Server) logRequests(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		rec := &recorder{ResponseWriter: w}
		next.ServeHTTP(rec, r)

		// The mux sets r.Pattern on this same request when it routes it. A
		// request the token check turned away never got that far.
		route := r.Pattern
		if route == "" {
			route = r.Method + " " + r.URL.Path
		}
		status := rec.status
		if status == 0 {
			status = http.StatusOK // the handler wrote nothing
		}
		attrs := []slog.Attr{slog.String("route", route)}
		if _, path, _ := strings.Cut(r.Pattern, " "); strings.HasPrefix(path, "/api/sessions/{id}") {
			attrs = append(attrs, slog.String("session", r.PathValue("id")))
		}
		attrs = append(attrs, rec.attrs...)
		attrs = append(attrs, slog.Int("status", status), slog.Int64("ms", time.Since(start).Milliseconds()))
		if rec.message != "" {
			attrs = append(attrs, slog.String("error", rec.message))
		}

		msg, level := "request", slog.LevelDebug
		if r.Method == http.MethodPost {
			msg = "action"
			if route != viewingRoute {
				level = slog.LevelInfo
			}
		}
		if status >= 500 {
			level = slog.LevelError
		}
		// The request's context is cancelled by now when the client hung up.
		s.log.LogAttrs(context.WithoutCancel(r.Context()), level, msg, attrs...)
	})
}

// WriteErrorWith is WriteError with more fields next to "error" in the
// answer, for a refusal the UI acts on (a merge on hold, a removal to
// confirm).
func WriteErrorWith(w http.ResponseWriter, status int, message string, extra map[string]any) {
	if rec, ok := w.(*recorder); ok {
		rec.message = message
	}
	body := map[string]any{"error": message}
	for k, v := range extra {
		body[k] = v
	}
	WriteJSON(w, status, body)
}
