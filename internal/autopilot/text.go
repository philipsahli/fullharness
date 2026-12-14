package autopilot

import (
	"encoding/json"
	"fmt"
	"maps"
	"strings"
)

// The words the user reads for an Autopilot status, in one place (ADR
// 0013): the badge, its tooltip, the Roadmap card, the Feature page, the
// flow graph and `fh status` all show these. The UI gets them in the
// snapshot and the autopilot event, as the "text" and "reasonText" of each
// Status and the "text" of each Why, and the snapshot's "reasonNames"
// (ReasonNames); it keeps no copy of its own. The badge's few fixed words
// ("Running", "Waiting ·", …) are drawn by the UI around those names, with
// bold parts; an e2e test checks the badge reads as Status.Text.

// names is what the user reads for each Stop point and reason.
var names = map[Reason]string{
	ReasonSpecApproval:      "Approve spec",
	ReasonScreenshot:        "Screenshot review",
	ReasonMerge:             "Merge",
	ReasonExited:            "Session exited",
	ReasonAsking:            "Agent asking",
	ReasonStuck:             "Agent stuck",
	ReasonUnsure:            "Agent unsure",
	ReasonChanges:           "Agent found problems",
	ReasonRework:            "Stuck after rework",
	ReasonAutopilotOff:      "Autopilot off",
	ReasonNotInNow:          "Not in Now",
	ReasonUpdating:          "fh is updating",
	ReasonPermission:        "Permission",
	ReasonMergeWaits:        "A PR waits for your merge",
	ReasonBlocked:           "A Ticket is blocked",
	ReasonNoSession:         "Branch with no Session",
	ReasonAgentWorktree:     "Branch in an Agent worktree",
	ReasonProjectBusy:       "Project busy",
	ReasonNothingToStart:    "Nothing to start",
	ReasonAllTicketsClosed:  "All Tickets closed: close the Spec",
	ReasonCloseSpec:         "Close Spec",
	ReasonConflicts:         "Conflicts with main",
	ReasonRoadmapCandidates: "Roadmap candidates",
	ReasonTriageProposal:    "Triage proposal",
}

// ReasonNames lists every reason's name, for the UI: it names a Stop point also
// on a badge it draws for an Inbox item and in the flow graph, where no
// Status carries the text.
func ReasonNames() map[Reason]string { return maps.Clone(names) }

// Name is r as the user reads it; a reason with no name reads as itself.
func (r Reason) Name() string {
	if n, ok := names[r]; ok {
		return n
	}
	return string(r)
}

// Text is the idle reason with its numbers, as the badge's tooltip, the
// Roadmap card and the Feature page show it.
func (w Why) Text() string {
	switch w.Reason {
	case ReasonMergeWaits:
		return fmt.Sprintf("PR #%d waits for your merge", w.PR)
	case ReasonBlocked:
		return fmt.Sprintf("Ticket #%s blocked by #%s", w.Ticket, w.Blocker)
	case ReasonNoSession:
		return fmt.Sprintf("#%s has a branch but no Session", w.Ticket)
	case ReasonAgentWorktree:
		return fmt.Sprintf("#%s's branch is in an Agent worktree", w.Ticket)
	case ReasonProjectBusy:
		// One Feature today; "#N, #M" once several run at once (#353).
		fs := make([]string, 0, len(w.Features)+1)
		for _, f := range w.Features {
			fs = append(fs, "#"+f)
		}
		if w.Ticket != "" {
			fs = append(fs, "triage of #"+w.Ticket)
		}
		return "Project busy with " + strings.Join(fs, ", ")
	default:
		return w.Reason.Name()
	}
}

// Text is the badge's words for s. An idle badge names its reason only
// while fh is updating; the tooltip (Why.Text) says every other one.
func (s Status) Text() string {
	switch s.Kind {
	case StatusRunning:
		t := "Running /" + s.Skill
		if s.Ticket != "" {
			t += " · #" + s.Ticket
		}
		return t
	case StatusWaiting:
		if s.Reason == ReasonPermission && s.Tool != "" {
			return "Waiting · allow " + s.Tool
		}
		return "Waiting · " + s.Reason.Name()
	case StatusFailed:
		return "Failed to start /" + s.Skill
	case StatusOff:
		if s.Reason != "" {
			return s.Reason.Name()
		}
		return "Off"
	case StatusIdle:
		if s.Reason == ReasonUpdating {
			return "Idle · " + s.Reason.Name()
		}
		return "Idle"
	case StatusDone:
		return "Done"
	}
	return string(s.Kind)
}

// MarshalJSON adds the reason's text for the UI.
func (w Why) MarshalJSON() ([]byte, error) {
	type plain Why // no MarshalJSON, so no loop
	return json.Marshal(struct {
		plain
		Text string `json:"text"`
	}{plain(w), w.Text()})
}

// MarshalJSON adds the badge's text, and the name of its reason, for the
// UI.
func (s Status) MarshalJSON() ([]byte, error) {
	type plain Status // no MarshalJSON, so no loop
	out := struct {
		plain
		Text       string `json:"text"`
		ReasonText string `json:"reasonText,omitempty"`
	}{plain: plain(s), Text: s.Text()}
	if s.Reason != "" {
		out.ReasonText = s.Reason.Name()
	}
	return json.Marshal(out)
}
