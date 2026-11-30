// Command fh starts the fullharness server on 127.0.0.1 and opens its UI in
// the browser. If fh already runs, it opens a new tab on that instance.
//
// Built with the tag "app" on macOS (make app), it shows the UI in its own
// window with a menu-bar icon instead (ADR 0011); see window.go.
package main

import (
	"flag"
	"fmt"
	"net/url"
	"os"

	"github.com/philipsahli/fullharness/internal/app"
)

// version is set by GoReleaser at release (-X main.version); a source build
// says "dev".
var version = "dev"

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "fh:", err)
		os.Exit(1)
	}
}

func run() error {
	port := flag.Int("port", 0, fmt.Sprintf("port to listen on (default: config.toml's port, else %d)", app.DefaultPort))
	noOpen := flag.Bool("no-open", false, "print the URL instead of opening the browser")
	uiURL := flag.String("ui-url", "", "open the UI from this origin instead (make dev uses the Vite dev server)")
	dir := flag.String("dir", "", "config and state folder (default ~/.config/fullharness)")
	verbose := flag.Bool("verbose", false, "log at debug level")
	dev := flag.Bool("dev", false, "keep the token across restarts so open tabs reload (make dev); needs --dir")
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

	if *dir == "" {
		d, err := app.DefaultDir()
		if err != nil {
			return err
		}
		*dir = d
	}
	opts := app.Options{
		Dir:     *dir,
		Dev:     *dev,
		Verbose: *verbose,
		Stderr:  os.Stderr,
	}
	flag.Visit(func(f *flag.Flag) {
		if f.Name == "port" {
			opts.Port = port
		}
	})
	mapURL := func(u string) string {
		if *uiURL != "" {
			return withOrigin(u, *uiURL)
		}
		return u
	}
	return launch(opts, mapURL, *noOpen)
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
