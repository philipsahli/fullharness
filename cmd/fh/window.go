//go:build darwin && app

package main

import (
	"github.com/philipsahli/fullharness/internal/app"
	"github.com/philipsahli/fullharness/internal/desktop"
)

// launch starts fh and shows its UI in fh's own window. --no-open starts with
// the window hidden and prints the URL. It returns when the user quits fh.
func launch(opts app.Options, mapURL func(string) string, noOpen bool) error {
	return desktop.Run(desktop.Config{Options: opts, MapURL: mapURL, Hidden: noOpen})
}
