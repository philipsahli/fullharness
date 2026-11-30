//go:build !(darwin && app)

package main

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"syscall"

	"github.com/philipsahli/fullharness/internal/app"
)

// launch starts fh and opens its UI in a browser tab, or prints the URL with
// --no-open. It returns when fh stops.
func launch(opts app.Options, mapURL func(string) string, noOpen bool) error {
	opts.OpenBrowser = func(u string) {
		u = mapURL(u)
		if noOpen {
			fmt.Println(u)
			return
		}
		if err := exec.Command("open", u).Run(); err != nil {
			fmt.Fprintf(os.Stderr, "fh: could not open the browser (%v); open this URL:\n%s\n", err, u)
		}
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	inst, err := app.Start(ctx, opts)
	if err != nil {
		return err
	}
	go func() {
		<-ctx.Done()
		if err := inst.Close(); err != nil {
			fmt.Fprintln(os.Stderr, "fh: stop:", err)
		}
	}()
	return inst.Wait()
}
