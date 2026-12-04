//go:build darwin && app

package main

import (
	"github.com/philipsahli/fullharness/internal/app"
	"github.com/philipsahli/fullharness/internal/desktop"
)

// build names this fh in the "fh started" log line.
const build = "app"

// launch starts fh and shows its UI in fh's own window; it returns when the
// user quits fh. When the app already runs, it brings that window to the
// front and returns at once, so the fh command opens no second window. An fh
// that runs without a window (started with --browser, or the build without
// the app) can show none; this launch then opens a window on that fh.
// --no-open starts with the window hidden and prints the URL. --browser opens
// a browser tab as the build without a window does.
func launch(cfg launchConfig) error {
	if cfg.browser {
		return launchBrowser(cfg)
	}
	// --no-open asks for no window, so it must not raise one either.
	if !cfg.noOpen && app.ShowRunningWindow(cfg.opts.Dir) {
		return nil
	}
	return desktop.Run(desktop.Config{Options: cfg.opts, MapURL: cfg.mapURL, Hidden: cfg.noOpen})
}
