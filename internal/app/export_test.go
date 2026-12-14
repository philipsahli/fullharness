package app

import (
	"log/slog"

	"github.com/philipsahli/fullharness/internal/autopilot"
	"github.com/philipsahli/fullharness/internal/autopilot/status"
	"github.com/philipsahli/fullharness/internal/tracker"
)

// StatusLog returns the writer of fh.log's "autopilot status" lines on
// log: each call is one round of the status goroutine. The status
// goroutine's rounds have no event a test can wait on, so a test that
// counts lines across rounds calls it here.
func StatusLog(log *slog.Logger) func(project string, on bool, board []tracker.Feature, statuses []status.Status) {
	return newStatusLog(log).note
}

// Look runs one Autopilot look at the Project at path, as Autopilot's
// timer does but past the board cache, and returns it. ok is false when
// the Project has Autopilot off or isn't registered: Autopilot never looks
// at it then.
//
// The Look is on no route, so the tests in app_test get it here (#683).
// This file is compiled only into the test binary, so fh itself has no
// such method.
func (i *Instance) Look(path string) (look autopilot.Look, ok bool) {
	for _, p := range autopilotProjects(i.projects) {
		if p.Path == path {
			return i.pilot.Step(p, true), true
		}
	}
	return autopilot.Look{}, false
}
