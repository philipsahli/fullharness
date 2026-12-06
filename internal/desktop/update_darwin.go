//go:build darwin && app

package desktop

import (
	"sync"

	"github.com/wailsapp/wails/v3/pkg/application"
)

// updateItem is "Update to vX" in the menu-bar menu (#390). It shows and
// hides with the Update notice's banner: fh tells it the release through
// app.UpdateOptions.Notice, with "" once the user dismissed the banner or
// skipped the version.
//
// fh's first check can end before the menu exists, so set keeps the release
// and attach applies it.
type updateItem struct {
	mu      sync.Mutex
	version string
	item    *application.MenuItem
}

// add puts the item into menu, hidden until fh reports a release. A click
// shows the window, where the banner is.
func (u *updateItem) add(menu *application.Menu, show func()) {
	item := menu.Add("Update").SetHidden(true).OnClick(func(*application.Context) { show() })
	u.mu.Lock()
	defer u.mu.Unlock()
	u.item = item
	u.apply()
}

// set is app.UpdateOptions.Notice. It returns at once.
func (u *updateItem) set(version string) {
	u.mu.Lock()
	defer u.mu.Unlock()
	u.version = version
	u.apply()
}

// apply changes the item on the main thread, where Wails builds the menu
// from the same fields. Wails keeps the call until the app runs, and runs
// the calls in order. The caller holds u.mu.
func (u *updateItem) apply() {
	item, version := u.item, u.version
	if item == nil {
		return
	}
	application.InvokeAsync(func() {
		if version != "" {
			item.SetLabel("Update to " + version)
		}
		item.SetHidden(version == "")
	})
}
