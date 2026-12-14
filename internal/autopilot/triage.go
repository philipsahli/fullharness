package autopilot

import (
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/philipsahli/fullharness/internal/tracker"
)

// The triage turn (#703, Spec #701): when Autopilot has nothing to build,
// it runs /triage on one Untriaged issue in propose-only mode. The turn's
// last message carries the proposal in a fenced block; the turn end
// records it as the Triage proposal Stop point of the Project, which
// takes no turn slot. Nothing is written to GitHub until the user accepts
// (#704).

// SkillTriage is the skill of a triage turn. Its Step has no Feature; its
// Ticket is the issue's number.
const SkillTriage = "triage"

// maxTriageTurns is how many triage turns one Project starts a day (UTC).
const maxTriageTurns = 5

// triageSkip is how long an issue whose Triage proposal the user answered
// is left out of the triage turns: a rejected one, and an accepted one
// that is still Untriaged (e.g. it only got needs-info).
const triageSkip = 7 * 24 * time.Hour

// TriageProposal is what a triage turn proposes to write to its issue.
// Raw and Error are set instead when its block is missing or malformed:
// the Stop point still waits, with the turn's last message.
type TriageProposal struct {
	Labels  []string `json:"labels,omitempty"`
	Parent  string   `json:"parent,omitempty"` // e.g. "#701"; empty: no parent
	Comment string   `json:"comment,omitempty"`
	Raw     string   `json:"raw,omitempty"`
	Error   string   `json:"error,omitempty"`
}

// triageFence opens the block a triage turn ends with.
const triageFence = "```fh-triage"

// TriageNote ends the prompt of a triage turn: it keeps the turn to a
// proposal and fixes the block parseTriageProposal reads.
const TriageNote = "\n\nfh's Autopilot runs this triage in propose-only mode. " +
	"Write nothing to GitHub: no gh issue edit, no gh issue comment, no label, no sub-issue or parent change, no new issue. " +
	"The user reads your proposal and fh writes it once they accept.\n\n" +
	"End your last message with this block, filled in:\n\n" +
	triageFence + "\n" +
	"labels: <comma-separated labels to add>\n" +
	"parent: <#N of the parent issue, or none>\n" +
	"comment:\n" +
	"<the comment to post on the issue, any number of lines>\n" +
	"```"

// parseTriageProposal reads the last fh-triage block of msg, a triage
// turn's last message. It fails when there is none, when it has no
// labels: or comment: line, or when it names no label.
func parseTriageProposal(msg string) (TriageProposal, error) {
	i := strings.LastIndex(msg, triageFence)
	if i < 0 {
		return TriageProposal{}, errors.New("no fh-triage block")
	}
	body := msg[i+len(triageFence):]
	end := strings.Index(body, "\n```")
	if end < 0 {
		return TriageProposal{}, errors.New("the fh-triage block is not closed")
	}
	var p TriageProposal
	var hasLabels, hasComment bool
	var comment []string
	for _, line := range strings.Split(body[:end], "\n") {
		if hasComment {
			comment = append(comment, line)
			continue
		}
		key, value, _ := strings.Cut(line, ":")
		value = strings.TrimSpace(value)
		switch strings.TrimSpace(key) {
		case "labels":
			hasLabels = true
			for _, l := range strings.Split(value, ",") {
				if l = strings.TrimSpace(l); l != "" {
					p.Labels = append(p.Labels, l)
				}
			}
		case "parent":
			if !strings.EqualFold(value, "none") {
				p.Parent = value
			}
		case "comment":
			hasComment = true
			if value != "" {
				comment = append(comment, value)
			}
		case "":
		default:
			return TriageProposal{}, errors.New("unknown line in the block: " + strings.TrimSpace(line))
		}
	}
	switch {
	case !hasLabels || len(p.Labels) == 0:
		return TriageProposal{}, errors.New("the block names no labels")
	case !hasComment:
		return TriageProposal{}, errors.New("the block has no comment: line")
	}
	p.Comment = strings.TrimSpace(strings.Join(comment, "\n"))
	return p, nil
}

// triageProposal is the Triage proposal msg carries, or one with the raw
// text and the parse error.
func triageProposal(msg string) *TriageProposal {
	p, err := parseTriageProposal(msg)
	if err != nil {
		return &TriageProposal{Raw: msg, Error: err.Error()}
	}
	return &p
}

// triageStep is the Step of a triage turn on issue (its number) in
// project, and of its Triage proposal.
func triageStep(project, issue string) Step {
	return Step{Project: project, Ticket: issue, Skill: SkillTriage}
}

// isTriage reports whether s is a triage turn's Step (triageStep). An
// Event or Action is about a triage turn or its proposal when its Step is.
func (s Step) isTriage() bool { return ProjectOwn(s.Feature) && s.Skill == SkillTriage }

// openProposals are the Project's Triage proposal Stop points the user
// hasn't answered, oldest first. One whose Accept failed to write carries
// the last write's error in Error (#704).
func (s Snapshot) openProposals() []Event {
	var out []Event
	for _, e := range s.History {
		if e.Project != s.Project || !e.isTriage() || e.Reason != ReasonTriageProposal {
			continue
		}
		switch e.Kind {
		case KindStop:
			out = append(out, e)
		case KindFailed:
			for i := range out {
				if out[i].Ticket == e.Ticket {
					out[i].Error = e.Error
				}
			}
		case KindUser:
			out = slices.DeleteFunc(out, func(o Event) bool { return o.Ticket == e.Ticket })
		}
	}
	return out
}

// OpenTriage is the proposal of the Triage proposal Stop point on issue
// (its number) in project; ok is false when none waits.
func (r *Runner) OpenTriage(project, issue string) (p TriageProposal, ok bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, e := range (Snapshot{Project: project, History: r.rec.History}).openProposals() {
		if e.Ticket == issue && e.Triage != nil {
			p, ok = *e.Triage, true
		}
	}
	return p, ok
}

// AnsweredTriage records the user's answer at the Triage proposal on issue
// in project: AnswerAccept once fh wrote the proposal, or AnswerReject
// with the user's reason in note. Either closes the Stop point and leaves
// the issue out of the triage turns for triageSkip, by the runner's clock.
func (r *Runner) AnsweredTriage(project, issue, answer, note string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.rec.History = append(r.rec.History, Event{Step: triageStep(project, issue),
		Kind: KindUser, Time: r.now().UTC(), Reason: ReasonTriageProposal, Answer: answer, Note: note})
	r.save()
}

// TriageWriteFailed records that writing the proposal on issue failed
// with err: the Stop point stays open and shows err until a write works.
func (r *Runner) TriageWriteFailed(project, issue string, err error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.rec.History = append(r.rec.History, Event{Step: triageStep(project, issue),
		Kind: KindFailed, Time: r.now().UTC(), Reason: ReasonTriageProposal, Error: err.Error()})
	r.save()
}

// triage is the Untriaged issue the runner starts a triage turn on, or
// nil: Autopilot may start an idle turn (mayIdle), no Triage proposal is
// open, fewer than maxTriageTurns started on Now's day, and the oldest
// GitHub issue whose proposal nobody answered within triageSkip.
func (s Snapshot) triage(held []Turn) *tracker.Untriaged {
	if !s.mayIdle(held) || len(s.openProposals()) > 0 {
		return nil
	}
	day := s.Now.UTC().Truncate(24 * time.Hour)
	started := 0
	skip := map[string]bool{}
	for _, e := range s.History {
		if e.Project != s.Project || !e.isTriage() {
			continue
		}
		if e.Kind == KindSkill && !e.Time.Before(day) {
			started++
		}
		if e.Kind == KindUser && e.Reason == ReasonTriageProposal && s.Now.Sub(e.Time) < triageSkip {
			skip[e.Ticket] = true
		}
	}
	if started >= maxTriageTurns {
		return nil
	}
	// The board lists them newest first.
	for i := len(s.Untriaged) - 1; i >= 0; i-- {
		if u := s.Untriaged[i]; u.Number != "" && !skip[u.Number] {
			return &u
		}
	}
	return nil
}

// proposalStatus is the waiting status of the Triage proposal e.
func (s Snapshot) proposalStatus(e Event) Status {
	return Status{Project: s.Project, Kind: StatusWaiting, Reason: ReasonTriageProposal,
		Skill: e.Skill, Ticket: e.Ticket, Session: e.Session, Triage: e.Triage, Error: e.Error}
}
