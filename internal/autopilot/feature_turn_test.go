package autopilot_test

import (
	"context"
	"io"
	"log/slog"
	"reflect"
	"testing"

	"github.com/philipsahli/fullharness/internal/autopilot"
	"github.com/philipsahli/fullharness/internal/classify"
	"github.com/philipsahli/fullharness/internal/session"
	"github.com/philipsahli/fullharness/internal/tracker"
)

// A Feature's next skill goes to its own Session in the Feature's Worktree
// only while that Session is at rest (#362). The states between, such as a
// turn whose verdict is pending, last too short to set up over HTTP, so
// this drives the runner with fake Deps, as runner_test.go does.
func TestAFeaturesNextSkillWaitsUntilItsSessionIsAtRest(t *testing.T) {
	const wt = "/repo.worktrees/fh/feature-login"
	retro := step("login", "", "retro")
	sent := []autopilot.Event{{Step: retro, Kind: autopilot.KindSkill, Session: "s1"}}
	fresh := []autopilot.Event{{Step: retro, Kind: autopilot.KindSkill, Session: "new"}}
	for _, c := range []struct {
		name           string
		state, waiting string
		worktree       string           // "" is the Feature's
		verdict        classify.Verdict // of the Session's last turn; "" is done
		ending         bool             // a turn ended, its verdict is pending
		later          bool             // another Feature's turn came after, so this one holds no turn slot
		want           []autopilot.Event
	}{
		{name: "idle", state: session.Idle, want: sent},
		{name: "its turn's end not looked at", state: session.Waiting, waiting: session.WaitingTurn, want: sent},
		{name: "the user's turn runs", state: session.Working},
		{name: "the user's turn asks for a permission", state: session.Waiting, waiting: session.WaitingPermission},
		{name: "starting again", state: session.Starting},
		{name: "a turn's verdict is pending", state: session.Idle, ending: true},
		{name: "at a Stop point", state: session.Idle, verdict: classify.Asking, later: true},
		{name: "exited", state: session.Exited, want: fresh},
		{name: "moved to another Worktree", state: session.Idle, worktree: "/repo.worktrees/other", want: fresh},
	} {
		t.Run(c.name, func(t *testing.T) {
			shipped := feature("login", ticket11Closed)
			shipped.Closed, shipped.Stage, shipped.Ref = true, tracker.StageShipped, "#login"
			board := []tracker.Feature{shipped}
			if c.verdict == "" {
				c.verdict = classify.Done
			}
			if c.worktree == "" {
				c.worktree = wt
			}
			a, h := turn(step("login", "", "to-tickets"), "s1", c.verdict)
			rec := autopilot.Record{Actions: []autopilot.Action{a}, History: h}
			if c.later {
				a, h := turn(step("search", "11", "implement"), "s2", classify.Done)
				rec.Actions, rec.History = append(rec.Actions, a), append(rec.History, h...)
			}
			s1 := sess("s1", c.state)
			s1.Waiting, s1.Worktree = c.waiting, c.worktree
			r, err := autopilot.New(autopilot.Deps{
				Projects:        func() []autopilot.Project { return []autopilot.Project{{Path: proj, Agent: "claude"}} },
				Board:           func(string, bool) ([]tracker.Feature, bool) { return board, true },
				Sessions:        &fakeSessions{list: []session.Summary{s1}},
				FeatureWorktree: func(string, string) string { return wt },
				Start:           func(autopilot.Start) (string, error) { return "new", nil },
				FollowUp:        func(string, string, string, string) error { return nil },
				Classify:        func(context.Context, classify.Input) classify.Result { return classify.Result{} },
				Load:            func(r *autopilot.Record) error { *r = rec; return nil },
				Save:            func(autopilot.Record) error { return nil },
				Log:             slog.New(slog.NewTextHandler(io.Discard, nil)),
			})
			if err != nil {
				t.Fatal(err)
			}
			if c.ending {
				r.TurnEnding("s1")
			}

			got := did(r.Step(autopilot.Project{Path: proj, Agent: "claude"}, false))

			want := c.want
			if want == nil {
				want = []autopilot.Event{}
			}
			if !reflect.DeepEqual(got, want) {
				t.Errorf("did %+v, want %+v", got, want)
			}
		})
	}
}
