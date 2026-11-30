// Package desktop runs fh as a macOS app: the server and a webview window in
// one process, with a menu-bar icon that keeps fh and its Sessions running
// after the window closes (ADR 0011).
//
// Run exists only in a build with the tag "app" on macOS (make app). It is
// the one place that imports Wails, which needs cgo and, on Linux, GTK and
// WebKit headers; without the tag nothing of Wails compiles. This file has no
// tag so that the package is never empty.
package desktop

import "github.com/philipsahli/fullharness/internal/app"

// Config is what Run needs for one launch.
type Config struct {
	// Options start the server. Run sets OpenBrowser and OpenExternal itself.
	Options app.Options
	// MapURL rewrites the URL the window loads (--ui-url). nil keeps it.
	MapURL func(url string) string
	// Hidden starts with the window hidden and prints the URL (--no-open).
	Hidden bool
}
