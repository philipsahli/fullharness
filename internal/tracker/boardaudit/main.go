// Command boardaudit compares a GitHub Project's board, as fh builds it,
// with the issue list it was built from, and prints what a user would miss
// on the board or the Roadmap: issues shown nowhere, Specs that are not a
// Feature, and Specs closed before their Tickets. It runs fh's own two
// reads (issues and PRs) through the user's gh login and writes nothing.
//
//	go run ./internal/tracker/boardaudit [repo folder, default .]
//
// It was written after a prose "part of #N" hid a Spec as a Ticket of a
// bug (#430): tests with made-up issues had not shown it, the real issue
// list did.
package main

import (
	"context"
	"fmt"
	"os"
	"slices"
	"strconv"
	"strings"

	"github.com/philipsahli/fullharness/internal/tracker"
)

func main() {
	repo := "."
	if len(os.Args) > 1 {
		repo = os.Args[1]
	}
	ctx := context.Background()
	issues, err := tracker.FetchIssues(ctx, repo)
	if err != nil {
		fmt.Fprintln(os.Stderr, tracker.Note(err))
		os.Exit(1)
	}
	prs, err := tracker.FetchPRs(ctx, repo)
	if err != nil {
		fmt.Fprintln(os.Stderr, tracker.Note(err))
		os.Exit(1)
	}
	fmt.Print(report(issues, tracker.ReadGitHub(issues, prs, nil)))
}

// report lists the differences between the issues and the board built
// from them. Each list says "none" when it is empty, so an empty answer
// is never mistaken for a list that was not checked.
func report(issues []tracker.Issue, board tracker.Board) string {
	feature := map[string]tracker.Feature{} // by Spec number
	ticketOf := map[string]string{}         // Ticket number → its Spec's number
	for _, f := range board.Features {
		feature[f.ID] = f
		for _, t := range f.Tickets {
			ticketOf[t.Number] = f.ID
		}
	}
	untriaged := map[string]bool{}
	for _, u := range board.Untriaged {
		untriaged[u.Number] = true
	}

	var nowhere, hiddenSpecs, unlabelled, closedEarly []string
	open := 0
	for _, i := range issues {
		n := strconv.Itoa(i.Number)
		var labels []string
		for _, l := range i.Labels.Nodes {
			labels = append(labels, l.Name)
		}
		line := fmt.Sprintf("#%d %s [%s]", i.Number, i.Title, strings.Join(labels, ", "))
		f, isFeature := feature[n]
		isSpec := slices.Contains(labels, tracker.SpecLabel)
		if isFeature && !isSpec && !f.Closed {
			unlabelled = append(unlabelled, line)
		}
		if isFeature && f.Closed {
			var left []string
			for _, t := range f.Tickets {
				if !t.Closed {
					left = append(left, "#"+t.Number)
				}
			}
			if len(left) > 0 {
				closedEarly = append(closedEarly, line+": open "+strings.Join(left, " "))
			}
		}
		if i.State == "CLOSED" {
			continue
		}
		open++
		// fh leaves wayfinder issues off the board on purpose.
		wayfinder := slices.ContainsFunc(labels, func(l string) bool { return strings.HasPrefix(l, "wayfinder:") })
		if !isFeature && ticketOf[n] == "" && !untriaged[n] && !wayfinder {
			nowhere = append(nowhere, line)
		}
		if isSpec && !isFeature {
			where := "shown nowhere"
			switch {
			case ticketOf[n] != "":
				where = "shown as a Ticket of #" + ticketOf[n]
			case untriaged[n]:
				where = "shown under Needs triage"
			}
			hiddenSpecs = append(hiddenSpecs, line+": "+where)
		}
	}

	var b strings.Builder
	fmt.Fprintf(&b, "%d issues (%d open), %d Features, %d under Needs triage\n",
		len(issues), open, len(board.Features), len(board.Untriaged))
	for _, l := range []struct {
		title string
		items []string
	}{
		{"Open issues shown nowhere", nowhere},
		{"Open issues with the spec label that are not a Feature", hiddenSpecs},
		{"Open Features whose Spec has no spec label", unlabelled},
		{"Specs closed with a Ticket still open (shown as Shipped, off the Roadmap)", closedEarly},
	} {
		fmt.Fprintf(&b, "\n%s: ", l.title)
		if len(l.items) == 0 {
			b.WriteString("none\n")
			continue
		}
		fmt.Fprintf(&b, "%d\n", len(l.items))
		for _, item := range l.items {
			b.WriteString("  " + item + "\n")
		}
	}
	return b.String()
}
