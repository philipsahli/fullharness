//go:build darwin && app

package desktop

import (
	"context"
	_ "embed"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"time"

	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"

	"github.com/philipsahli/fullharness/internal/app"
)

// trayIcon is a template image: macOS draws it in the menu bar's own colour,
// so it has to be black on a clear background (scripts/make-icons.sh).
//
//go:embed tray-template.png
var trayIcon []byte

// markWindow runs in the window after every page load. It is how the UI
// knows it runs in fh's own window and not in a browser tab
// (web/src/external.ts). The mark belongs to the window, not the server: a
// browser tab on the same fh must not get it, and the window gets it also
// when it shows an fh that was started from a terminal.
const markWindow = "window.fhWindow = true;"

// Run starts fh and shows its UI in a window. It returns when the user quits
// fh; on macOS a quit usually ends the process before Run returns, so
// everything that must happen at a quit is in the shutdown hook.
func Run(cfg Config) error {
	useLoginShellPath()

	// Start calls OpenBrowser before it returns, also when it hands off to an
	// fh that already runs, so url is set once Start is back.
	var url string
	opts := cfg.Options
	opts.OpenBrowser = func(u string) { url = cfg.MapURL(u) }
	notes := notifyThroughApp(&opts)
	quit := &quitter{}
	opts.Quit = quit.now
	// The fh command, typed while this app runs, asks for the window.
	var shower windowShower
	opts.ShowWindow = shower.show
	var update updateItem
	opts.Update.Notice = update.set
	opts.Update.Restart = func() { restartApp(quit.now) }
	inst, err := app.Start(context.Background(), opts)
	if err != nil {
		alert(err)
		return err
	}
	if cfg.Hidden {
		fmt.Println(url)
	}

	wails := application.New(application.Options{
		Name:        "fh",
		Description: "fullharness",
		Mac: application.MacOptions{
			// Closing the window keeps fh and its Sessions running.
			ApplicationShouldTerminateAfterLastWindowClosed: false,
		},
		// Quit fh and Cmd+Q ask first while Sessions run (quit_darwin.go).
		ShouldQuit: func() bool { return quit.should(inst) },
		// Wails' own handler quits through ShouldQuit, which would answer
		// Ctrl+C with the Quit warning; quit.onSignals quits at once.
		DisableDefaultSignalHandler: true,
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
	window := wails.Window.NewWithOptions(application.WebviewWindowOptions{
		Title:     "fh",
		Width:     1280,
		Height:    860,
		MinWidth:  720,
		MinHeight: 480,
		URL:       url,
		JS:        markWindow + announceWindow,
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
	// A click on a Notification shows the window on that Session.
	notes.onClick(func(session string) {
		show()
		window.ExecJS(openSessionJS(session))
	})
	quit.ready(wails.Quit, show)
	quit.onSignals()
	shower.set(show)
	// A click on the Dock icon while the window is hidden.
	wails.Event.OnApplicationEvent(events.Mac.ApplicationShouldHandleReopen, func(*application.ApplicationEvent) {
		show()
	})

	menu := wails.NewMenu()
	menu.Add("Open fh").OnClick(func(*application.Context) { show() })
	update.add(menu, show)
	menu.Add("Install command-line tool").OnClick(func(*application.Context) { installCLI(wails) })
	menu.AddSeparator()
	menu.Add("Quit fh").OnClick(func(*application.Context) { wails.Quit() })
	wails.SystemTray.New().SetTemplateIcon(trayIcon).SetMenu(menu)

	return wails.Run()
}

// useLoginShellPath gives fh the PATH the user has in a terminal. An app
// started from Finder, the Dock or Spotlight gets launchd's PATH
// (/usr/bin:/bin:/usr/sbin:/sbin), where fh finds no claude, gh, npx,
// copilot or opencode, and so could start no Session. A terminal sets TERM;
// then PATH is already the user's and nothing runs.
//
// It asks the login shell, because PATH is built by the shell's start files
// (.zprofile, .zshrc) and no API returns the result. If that fails, fh keeps
// the short PATH and says so; the UI then shows the Agents as not installed.
func useLoginShellPath() {
	if os.Getenv("TERM") != "" {
		return
	}
	shell := os.Getenv("SHELL")
	if shell == "" {
		shell = "/bin/zsh" // the macOS default
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	// Start files may print; the PATH is on a line of its own at the end.
	out, err := exec.CommandContext(ctx, shell, "-ilc", `printf '\n%s\n' "$PATH"`).Output()
	lines := strings.Split(strings.TrimSpace(string(out)), "\n")
	path := strings.TrimSpace(lines[len(lines)-1])
	if err != nil || !strings.HasPrefix(path, "/") {
		fmt.Fprintf(os.Stderr, "fh: could not read PATH from %s (%v); Agent CLIs outside %s will not be found\n", shell, err, os.Getenv("PATH"))
		return
	}
	if err := os.Setenv("PATH", path); err != nil {
		fmt.Fprintln(os.Stderr, "fh: set PATH:", err)
	}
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
