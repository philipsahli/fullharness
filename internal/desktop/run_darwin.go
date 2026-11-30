//go:build darwin && app

package desktop

import (
	"context"
	_ "embed"
	"fmt"
	"os"
	"os/exec"

	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"

	"github.com/philipsahli/fullharness/internal/app"
)

// trayIcon is a template image: macOS draws it in the menu bar's own colour,
// so it has to be black on a clear background (scripts/make-icons.sh).
//
//go:embed tray-template.png
var trayIcon []byte

// Run starts fh and shows its UI in a window. It returns when the user quits
// fh; on macOS a quit usually ends the process before Run returns, so
// everything that must happen at a quit is in the shutdown hook.
func Run(cfg Config) error {
	// Start calls OpenBrowser before it returns, also when it hands off to an
	// fh that already runs, so url is set once Start is back.
	var url string
	opts := cfg.Options
	opts.OpenBrowser = func(u string) { url = u }
	opts.OpenExternal = openExternal
	inst, err := app.Start(context.Background(), opts)
	if err != nil {
		alert(err)
		return err
	}
	if cfg.MapURL != nil {
		url = cfg.MapURL(url)
	}
	if cfg.Hidden {
		fmt.Println(url)
	}

	w := application.New(application.Options{
		Name:        "fh",
		Description: "fullharness",
		Mac: application.MacOptions{
			// Closing the window keeps fh and its Sessions running.
			ApplicationShouldTerminateAfterLastWindowClosed: false,
		},
		// Quit fh, Cmd+Q and a signal all end here, once. When Start handed
		// off to another fh, Close does nothing and that fh keeps running.
		OnShutdown: func() {
			if err := inst.Close(); err != nil {
				fmt.Fprintln(os.Stderr, "fh: stop:", err)
			}
		},
	})

	// The window loads fh's own listener, not Wails' asset handler: that
	// handler refuses WebSocket upgrades, and the server's token, cookie and
	// origin checks hold as they do for a browser tab.
	window := w.Window.NewWithOptions(application.WebviewWindowOptions{
		Title:     "fh",
		Width:     1280,
		Height:    860,
		MinWidth:  720,
		MinHeight: 480,
		URL:       url,
		Hidden:    cfg.Hidden,
	})
	window.RegisterHook(events.Common.WindowClosing, func(e *application.WindowEvent) {
		window.Hide()
		e.Cancel()
	})
	show := func() {
		window.Show()
		window.Focus()
	}
	// A click on the Dock icon while the window is hidden.
	w.Event.OnApplicationEvent(events.Mac.ApplicationShouldHandleReopen, func(*application.ApplicationEvent) {
		show()
	})

	menu := w.NewMenu()
	menu.Add("Open fh").OnClick(func(*application.Context) { show() })
	menu.AddSeparator()
	menu.Add("Quit fh").OnClick(func(*application.Context) { w.Quit() })
	w.SystemTray.New().SetTemplateIcon(trayIcon).SetMenu(menu)

	return w.Run()
}

// openExternal hands a URL to macOS, which opens it in the default browser
// or the app registered for its scheme. The server has checked the scheme.
func openExternal(url string) error {
	return exec.Command("open", url).Run()
}

// alert shows a start error in a dialog: fh started from Finder or the Dock
// has no terminal to print it to. The message is passed as an argument, not
// spliced into the script, so its text can't change the script.
func alert(err error) {
	// Best effort: the caller also returns err, which cmd/fh prints.
	_ = exec.Command("osascript",
		"-e", "on run argv",
		"-e", `display alert "fh could not start" message (item 1 of argv) as critical`,
		"-e", "end run",
		err.Error()).Run()
}
