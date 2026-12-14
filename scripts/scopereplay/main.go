// Command scopereplay runs the Scope check's replay set
// (internal/scopecheck/replayset.jsonl) against the classifier config.toml
// sets, and prints agreement, latency and cost per check (#572). It calls
// the real classifier and spends tokens, so `make check` does not run it:
//
//	make scope-replay
//	go run ./scripts/scopereplay --dir ~/.config/fullharness
package main

import (
	"context"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"slices"
	"strings"

	"github.com/philipsahli/fullharness/internal/app"
	"github.com/philipsahli/fullharness/internal/classify"
	"github.com/philipsahli/fullharness/internal/scopecheck"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "scopereplay:", err)
		os.Exit(1)
	}
}

func run() error {
	def, err := app.DefaultDir()
	if err != nil {
		return err
	}
	dir := flag.String("dir", def, "fh's config folder, whose config.toml names the classifier")
	flag.Parse()

	p, set, err := app.ClassifierProvider(*dir)
	if err != nil {
		return err
	}
	from := "[classifier] in config.toml"
	if !set {
		// The Scope check is off without [classifier]; measure the command
		// it would get.
		from = "the default: config.toml has no [classifier]"
	}
	// The replay's records go to a folder of their own, not into the
	// user's classifier.jsonl.
	tmp, err := os.MkdirTemp("", "scopereplay")
	if err != nil {
		return err
	}
	defer func() { _ = os.RemoveAll(tmp) }() // a leftover temp folder loses nothing
	c, err := classify.New(p, tmp, slog.New(slog.DiscardHandler))
	if err != nil {
		return err
	}
	cases, err := scopecheck.ReplaySet()
	if err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()

	fmt.Printf("classifier: %s (%s)\n", p.Name(), from)
	fmt.Printf("running %d messages, one at a time...\n", len(cases))
	rep, err := scopecheck.Replay(ctx, c, cases)
	if err != nil {
		return err
	}
	printReport(rep)
	return nil
}

func printReport(rep scopecheck.Report) {
	n := len(rep.Cases)
	fmt.Printf("\nagreement:   %d of %d (%.0f%%)\n", rep.Agree, n, 100*float64(rep.Agree)/float64(max(n, 1)))
	fmt.Printf("held back:   %d (should go out, check said out)\n", rep.HeldBack)
	fmt.Printf("missed:      %d (off-topic, check let it through)\n", rep.Missed)
	fmt.Printf("failed:      %d (classifier failed, not by time, or gave no usable answer; counted as in)\n", rep.Failed)
	fmt.Printf("latency:     median %d ms, p95 %d ms\n", rep.Median.Milliseconds(), rep.P95.Milliseconds())
	fmt.Printf("timed out:   %d (ran out of %v, as in fh; counted as in)\n", rep.OverTimeout, scopecheck.Timeout)
	fmt.Printf("cost/check:  $%.5f\n", rep.CostPerCheck)

	groups := map[string][2]int{} // agree, total
	for _, rc := range rep.Cases {
		g := groups[rc.Group]
		g[1]++
		if rc.Got.Verdict == rc.Want {
			g[0]++
		}
		groups[rc.Group] = g
	}
	names := make([]string, 0, len(groups))
	for name := range groups {
		names = append(names, name)
	}
	slices.Sort(names)
	fmt.Println("\nby group:")
	for _, name := range names {
		fmt.Printf("  %-21s %d of %d\n", name, groups[name][0], groups[name][1])
	}

	fmt.Println("\nwrong:")
	for _, rc := range rep.Cases {
		if rc.Got.Verdict == rc.Want {
			continue
		}
		fmt.Printf("  [%s] %q\n    want %s, got %s (%s), %d ms\n", rc.Group, oneLine(rc.Message), rc.Want, rc.Got.Verdict, rc.Got.Reason, rc.Latency.Milliseconds())
	}
	// A failed check is in, so on a row that wants in it agrees and is not
	// listed above; it still says whether the answer format holds (#630).
	// A timed-out check is counted under "timed out" only. The error of an
	// unparsed answer quotes the raw answer.
	fmt.Println("\nfailed:")
	for _, rc := range rep.Cases {
		if rc.Got.Err != nil && !rc.TimedOut {
			fmt.Printf("  [%s] %q\n    %v, %d ms\n", rc.Group, oneLine(rc.Message), rc.Got.Err, rc.Latency.Milliseconds())
		}
	}
}

func oneLine(s string) string { return strings.ReplaceAll(s, "\n", " / ") }
