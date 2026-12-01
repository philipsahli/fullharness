//go:build darwin && app

package main

import "github.com/philipsahli/fullharness/internal/desktop"

// launch starts fh and shows its UI in fh's own window. --no-open starts with
// the window hidden and prints the URL. It returns when the user quits fh.
func launch(cfg launchConfig) error {
	return desktop.Run(desktop.Config{Options: cfg.opts, MapURL: cfg.mapURL, Hidden: cfg.noOpen})
}
