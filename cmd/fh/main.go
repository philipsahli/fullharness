// Command fh starts the fullharness server on 127.0.0.1 and opens its UI in
// the browser. If fh already runs, it opens a new tab on that instance.
//
// Built with the tag "app" on macOS (make app), it shows the UI in its own
// window with a menu-bar icon instead (ADR 0011), and when the app already
// runs it brings that window to the front and exits; see window.go. With
// --browser that build opens a browser tab like the other.
package main

import (
	"flag"
	"fmt"
	"net/url"
	"os"
	"os/exec"

	"github.com/philipsahli/fullharness/internal/app"
)

// version is stamped at build time (-X main.version): GoReleaser sets the
// release's tag without its v (0.3.0), make build and make app set git
// describe (v0.3.0-12-g4f9c2ab). A plain go build says "dev". fh reads its
// Release channel from it (internal/version).
var version = "dev"

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "fh:", err)
		os.Exit(1)
	}
}

func run() error {
	if len(os.Args) > 1 && os.Args[1] == "status" {
		return runStatus(os.Args[2:])
	}
	if len(os.Args) > 1 && os.Args[1] == "watch" {
		return runWatch(os.Args[2:])
	}
	port := flag.Int("port", 0, fmt.Sprintf("port to listen on (default: config.toml's port, else %d)", app.DefaultPort))
	noOpen := flag.Bool("no-open", false, "print the URL instead of opening the browser")
	browser := flag.Bool("browser", false, "open the UI in a browser tab, also when this fh is the macOS app")
	uiURL := flag.String("ui-url", "", "open the UI from this origin instead (make dev uses the Vite dev server)")
	dir := flag.String("dir", "", "config, state and log folder (default ~/.config/fullharness, logs in the OS's log folder)")
	verbose := flag.Bool("verbose", false, "log at debug level")
	dev := flag.Bool("dev", false, "keep the token across restarts so open tabs reload (make dev); needs --dir")
	releasesURL := flag.String("releases-url", app.DefaultReleasesURL, "where fh asks for newer releases; empty never asks (tests name a local server)")
	showVersion := flag.Bool("version", false, "print fh's version and exit")
	flag.Parse()

	if *showVersion {
		fmt.Println("fh", version)
		return nil
	}

	// --dev keeps a token in a file across launches; never do that for the
	// real config folder, where a new token per launch is the protection.
	if *dev && *dir == "" {
		return fmt.Errorf("--dev needs --dir, a separate folder from your real fh")
	}

	config, logs, err := configAndLogDirs(*dir)
	if err != nil {
		return err
	}
	if *dir == "" {
		if logs, err = app.MoveLogs(config, logs); err != nil {
			// fh still runs, logging to the config folder this time, and
			// tries the move again at the next start.
			fmt.Fprintln(os.Stderr, "fh: move logs:", err)
		}
	}
	previousCrash, err := app.KeepCrashes(logs)
	if err != nil {
		// fh still runs; only a crash of this run would leave no file.
		fmt.Fprintln(os.Stderr, "fh: crash.log:", err)
	}
	opts := app.Options{
		Dir:           config,
		LogDir:        logs,
		Version:       version,
		Build:         build,
		Dev:           *dev,
		Verbose:       *verbose,
		Stderr:        os.Stderr,
		PreviousCrash: previousCrash,
		OpenExternal:  openURL,
		Update:        app.UpdateOptions{ReleasesURL: *releasesURL},
	}
	flag.Visit(func(f *flag.Flag) {
		if f.Name == "port" {
			opts.Port = port
		}
	})
	return launch(launchConfig{
		opts:    opts,
		noOpen:  *noOpen,
		browser: *browser,
		mapURL: func(u string) string {
			if *uiURL != "" {
				return withOrigin(u, *uiURL)
			}
			return u
		},
	})
}

// configAndLogDirs returns the config folder and the log folder for the
// --dir flag dir. With --dir both are that folder; without, they are
// ~/.config/fullharness and the OS's log folder (#481).
func configAndLogDirs(dir string) (config, logs string, err error) {
	if dir != "" {
		return dir, dir, nil
	}
	if config, err = app.DefaultDir(); err != nil {
		return "", "", err
	}
	if logs, err = app.DefaultLogDir(); err != nil {
		return "", "", err
	}
	return config, logs, nil
}

// runStatus is "fh status": it prints Autopilot's status from the fh that
// runs for --dir and changes nothing there (#662, ADR 0031). With no fh
// running it returns an error, so fh exits non-zero.
func runStatus(args []string) error {
	fs := flag.NewFlagSet("fh status", flag.ContinueOnError)
	asJSON := fs.Bool("json", false, "print the status as JSON")
	dir := fs.String("dir", "", "config and state folder of the fh to read (default ~/.config/fullharness)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *dir == "" {
		d, err := app.DefaultDir()
		if err != nil {
			return err
		}
		*dir = d
	}
	return app.PrintStatus(*dir, os.Stdout, *asJSON)
}

// launchConfig is what either way to show the UI needs: a browser tab
// (browser.go) or fh's own window (window.go, build tag "app").
type launchConfig struct {
	opts app.Options
	// mapURL moves the UI's URL to another origin (--ui-url).
	mapURL func(url string) string
	// noOpen prints the URL instead of showing the UI (--no-open).
	noOpen bool
	// browser asks for a browser tab also from the app build (--browser).
	// The build without a window opens a tab anyway.
	browser bool
}

// openURL hands a URL to macOS, which opens it in the default browser or
// the app registered for its scheme.
func openURL(u string) error {
	return exec.Command("open", u).Run()
}

// withOrigin moves u onto origin, keeping its path and query.
func withOrigin(u, origin string) string {
	pu, err := url.Parse(u)
	if err != nil {
		return u
	}
	po, err := url.Parse(origin)
	if err != nil {
		return u
	}
	pu.Scheme, pu.Host = po.Scheme, po.Host
	return pu.String()
}
