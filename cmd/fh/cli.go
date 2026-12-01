//go:build !(darwin && app)

package main

// launch shows the UI in a browser tab: this build has no window, so
// --browser changes nothing here.
func launch(cfg launchConfig) error {
	return launchBrowser(cfg)
}
