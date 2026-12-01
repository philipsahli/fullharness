package main

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"github.com/philipsahli/fullharness/internal/app"
)

// launchBrowser starts fh and opens its UI in a browser tab, or prints the
// URL with --no-open. It returns when fh stops. When fh already runs, the
// app included, it opens the tab on that one and returns at once.
func launchBrowser(cfg launchConfig) error {
	opts := cfg.opts
	opts.OpenBrowser = func(u string) {
		u = cfg.mapURL(u)
		if cfg.noOpen {
			fmt.Println(u)
			return
		}
		if err := openURL(u); err != nil {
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
