package app

import "github.com/philipsahli/fullharness/internal/autopilot"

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
