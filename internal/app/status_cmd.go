package app

import (
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/philipsahli/fullharness/internal/autopilot/status"
	"github.com/philipsahli/fullharness/internal/fileutil"
	"github.com/philipsahli/fullharness/internal/project"
	"github.com/philipsahli/fullharness/internal/server"
	"github.com/philipsahli/fullharness/internal/session"
)

// fh status (#662, ADR 0030) reads Autopilot's status from a running fh.
// It has its own route and its own credential, so a status reader can
// never act as a tab: the credential opens GET statusPath and nothing else.

const (
	// readerFileName holds the port and the read-only credential for local
	// status readers. fileutil.WriteAtomic writes it with mode 0600.
	readerFileName = "status-reader.json"
	statusPath     = "/api/status"
)

// ErrNotRunning: no fh runs for the folder fh status reads.
var ErrNotRunning = errors.New("no fh is running")

type readerInfo struct {
	PID        int    `json:"pid"`
	Port       int    `json:"port"`
	Credential string `json:"credential"`
}

func writeReaderFile(dir string, ri readerInfo) error {
	b, err := json.Marshal(ri)
	if err != nil {
		return err
	}
	return fileutil.WriteAtomic(filepath.Join(dir, readerFileName), b)
}

// removeReaderFile removes the reader file only if it still holds
// credential, so a stale instance never deletes a newer one's file.
func removeReaderFile(dir, credential string) error {
	b, err := os.ReadFile(filepath.Join(dir, readerFileName))
	if err != nil {
		return nil // nothing to remove
	}
	var ri readerInfo
	if json.Unmarshal(b, &ri) != nil || ri.Credential != credential {
		return nil
	}
	err = os.Remove(filepath.Join(dir, readerFileName))
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	return err
}

// StatusReport is what GET /api/status answers and fh status --json
// prints: per Project with Autopilot on or a live Session, its Features'
// Autopilot statuses and its live Sessions.
type StatusReport struct {
	Projects []StatusProject `json:"projects"`
}

// StatusProject is one Project of a StatusReport.
type StatusProject struct {
	Name      string `json:"name"`
	Path      string `json:"path"`
	Autopilot bool   `json:"autopilot"`
	// Features are the Features whose Autopilot status is not off: those
	// in Now, and a turn that runs on outside Now. Empty with Autopilot off.
	Features []StatusFeature `json:"features"`
	Sessions []StatusSession `json:"sessions"`
}

// StatusFeature is one Feature's Autopilot status as fh works it out for
// the UI (status.Status), with Text, the words the badge and the Roadmap
// card show.
type StatusFeature struct {
	Feature string      `json:"feature"`
	Title   string      `json:"title,omitempty"`
	Kind    status.Kind `json:"kind"`
	Skill   string      `json:"skill,omitempty"`
	Ticket  string      `json:"ticket,omitempty"`
	// Reason is the Stop point of a waiting status, or the idle reason of
	// an idle one; Why is the idle reason with its numbers.
	Reason     status.Reason `json:"reason,omitempty"`
	Why        *status.Why   `json:"why,omitempty"`
	Tool       string        `json:"tool,omitempty"`
	Error      string        `json:"error,omitempty"`
	OutsideNow bool          `json:"outsideNow,omitempty"`
	Since      time.Time     `json:"since,omitzero"`
	Text       string        `json:"text"`
}

// StatusSession is one live Session: Starting, Working or Waiting.
type StatusSession struct {
	ID       string `json:"id"`
	Title    string `json:"title"`
	Worktree string `json:"worktree"`
	// State is "running" (Starting or Working) or "waiting".
	State string `json:"state"`
}

// statusReport reads what fh already holds in memory, like runningNow: no
// git or gh call, and nothing changes.
func statusReport(reg *project.Registry, sessions *session.Manager, statuses *autopilotStatuses, titles *featureTitles) StatusReport {
	all, sts := sessions.List(), statuses.List()
	out := StatusReport{Projects: []StatusProject{}}
	for _, p := range reg.List() {
		sp := StatusProject{Name: p.Name, Path: p.Path, Autopilot: p.Autopilot, Features: []StatusFeature{}, Sessions: []StatusSession{}}
		for _, st := range sts {
			if st.Project != p.Path || st.Kind == status.Off {
				continue
			}
			sf := StatusFeature{Feature: st.Feature, Title: titles.of(st.Project, st.Feature), Kind: st.Kind, Skill: st.Skill, Ticket: st.Ticket,
				Reason: st.Reason, Tool: st.Tool, Error: st.Error, OutsideNow: st.OutsideNow, Since: st.Since, Text: statusText(st)}
			if st.Kind == status.Idle && st.Why.Reason != "" {
				why := st.Why
				sf.Why = &why
			}
			sp.Features = append(sp.Features, sf)
		}
		for _, s := range all {
			if s.Project != p.Path {
				continue
			}
			switch s.State {
			case session.Starting, session.Working:
				sp.Sessions = append(sp.Sessions, StatusSession{ID: s.ID, Title: s.Title, Worktree: s.Worktree, State: "running"})
			case session.Waiting:
				sp.Sessions = append(sp.Sessions, StatusSession{ID: s.ID, Title: s.Title, Worktree: s.Worktree, State: "waiting"})
			}
		}
		if p.Autopilot || len(sp.Features) > 0 || len(sp.Sessions) > 0 {
			out.Projects = append(out.Projects, sp)
		}
	}
	return out
}

// registerStatusRoute serves the StatusReport to local readers with the
// read-only credential, and writes that credential to dir for them. It
// returns the credential, for removeReaderFile at Close.
func registerStatusRoute(srv *server.Server, dir string, port int, report func() StatusReport) (string, error) {
	credential := rand.Text()
	srv.HandleReadOnly(statusPath, credential, func(w http.ResponseWriter, _ *http.Request) {
		server.WriteJSON(w, http.StatusOK, report())
	})
	if err := writeReaderFile(dir, readerInfo{PID: os.Getpid(), Port: port, Credential: credential}); err != nil {
		return "", fmt.Errorf("write %s: %w", readerFileName, err)
	}
	return credential, nil
}

// ReadStatus asks the fh that runs for dir for its StatusReport. It
// returns ErrNotRunning when no fh runs there, also when one left its
// reader file behind.
func ReadStatus(dir string) (StatusReport, error) {
	var rep StatusReport
	b, err := os.ReadFile(filepath.Join(dir, readerFileName))
	if err != nil {
		return rep, fmt.Errorf("%w for %s", ErrNotRunning, dir)
	}
	var ri readerInfo
	if json.Unmarshal(b, &ri) != nil || ri.Port == 0 || ri.Credential == "" {
		return rep, fmt.Errorf("%w for %s", ErrNotRunning, dir)
	}
	req, err := http.NewRequest(http.MethodGet, fmt.Sprintf("http://127.0.0.1:%d%s", ri.Port, statusPath), nil)
	if err != nil {
		return rep, err
	}
	req.Header.Set("Authorization", "Bearer "+ri.Credential)
	c := http.Client{Timeout: 5 * time.Second}
	resp, err := c.Do(req)
	if err != nil {
		// A reader file left behind by an fh that no longer runs.
		return rep, fmt.Errorf("%w for %s", ErrNotRunning, dir)
	}
	defer func() { _ = resp.Body.Close() }() // the body is read below; a close error changes nothing
	if resp.StatusCode != http.StatusOK {
		// Another program, or an fh started since, holds the port.
		return rep, fmt.Errorf("%w for %s (port %d answered %s)", ErrNotRunning, dir, ri.Port, resp.Status)
	}
	if err := json.NewDecoder(resp.Body).Decode(&rep); err != nil {
		return rep, fmt.Errorf("read fh's status: %w", err)
	}
	return rep, nil
}

// PrintStatus prints the StatusReport of the fh that runs for dir to w, as
// JSON when asJSON is set, else as text. It prints nothing when no fh runs
// and returns ErrNotRunning.
func PrintStatus(dir string, w io.Writer, asJSON bool) error {
	rep, err := ReadStatus(dir)
	if err != nil {
		return err
	}
	if asJSON {
		enc := json.NewEncoder(w)
		enc.SetIndent("", "  ")
		return enc.Encode(rep)
	}
	var b strings.Builder
	if len(rep.Projects) == 0 {
		b.WriteString("No Project has Autopilot on or a live Session.\n")
	}
	for i, p := range rep.Projects {
		if i > 0 {
			b.WriteString("\n")
		}
		on := "Autopilot off"
		if p.Autopilot {
			on = "Autopilot on"
		}
		fmt.Fprintf(&b, "%s  %s  (%s)\n", p.Name, on, p.Path)
		if p.Autopilot && len(p.Features) == 0 {
			b.WriteString("  No Feature in Now\n")
		}
		for _, f := range p.Features {
			fmt.Fprintf(&b, "  #%s", f.Feature)
			if f.Title != "" {
				fmt.Fprintf(&b, " %s", f.Title)
			}
			fmt.Fprintf(&b, ": %s\n", f.Text)
		}
		for _, s := range p.Sessions {
			fmt.Fprintf(&b, "  Session %q %s in %s\n", s.Title, s.State, s.Worktree)
		}
	}
	_, err = io.WriteString(w, b.String())
	return err
}

// reasonName is what the user reads for each Stop point and reason, as
// web/src/Autopilot.tsx words it.
var reasonName = map[status.Reason]string{
	status.SpecApproval:     "Approve spec",
	status.Screenshot:       "Screenshot review",
	status.Merge:            "Merge",
	status.Exited:           "Session exited",
	status.Asking:           "Agent asking",
	status.Stuck:            "Agent stuck",
	status.Unsure:           "Agent unsure",
	"changes":               "Agent found problems",
	status.Rework:           "Stuck after rework",
	status.AutopilotOff:     "Autopilot off",
	status.NotInNow:         "Not in Now",
	status.Updating:         "fh is updating",
	status.Permission:       "Permission",
	status.MergeWaits:       "A PR waits for your merge",
	status.Blocked:          "A Ticket is blocked",
	status.NoSession:        "Branch with no Session",
	status.AgentWorktree:    "Branch in an Agent worktree",
	status.ProjectBusy:      "Project busy",
	status.NothingToStart:   "Nothing to start",
	status.AllTicketsClosed: "All Tickets closed: close the Spec",
	"close-spec":            "Close Spec",
	status.Conflicts:        "Conflicts with main",
}

func nameOf(r status.Reason) string {
	if n, ok := reasonName[r]; ok {
		return n
	}
	return string(r)
}

// whyText is one idle reason with its numbers, as the Roadmap card words
// it (whyText in web/src/Autopilot.tsx).
func whyText(w status.Why) string {
	switch w.Reason {
	case status.MergeWaits:
		return fmt.Sprintf("PR #%d waits for your merge", w.PR)
	case status.Blocked:
		return fmt.Sprintf("Ticket #%s blocked by #%s", w.Ticket, w.Blocker)
	case status.NoSession:
		return fmt.Sprintf("#%s has a branch but no Session", w.Ticket)
	case status.AgentWorktree:
		return fmt.Sprintf("#%s's branch is in an Agent worktree", w.Ticket)
	case status.ProjectBusy:
		fs := make([]string, len(w.Features))
		for i, f := range w.Features {
			fs[i] = "#" + f
		}
		return "Project busy with " + strings.Join(fs, ", ")
	default:
		return nameOf(w.Reason)
	}
}

// statusText is one Autopilot status in the badge's words, with the idle
// reason the Roadmap card shows under an idle badge.
func statusText(s status.Status) string {
	switch s.Kind {
	case status.Running:
		t := "running /" + s.Skill
		if s.Ticket != "" {
			t += " · #" + s.Ticket
		}
		if s.OutsideNow {
			t += " · Session running outside Now"
		}
		return t
	case status.Waiting:
		if s.Reason == status.Permission && s.Tool != "" {
			return "waiting · allow " + s.Tool
		}
		return "waiting · " + nameOf(s.Reason)
	case status.Failed:
		t := "failed to start /" + s.Skill
		if s.Error != "" {
			t += ": " + s.Error
		}
		return t
	case status.Idle:
		if s.Why.Reason != "" {
			return "idle · " + whyText(s.Why)
		}
		if s.Reason != "" {
			return "idle · " + nameOf(s.Reason)
		}
		return "idle"
	case status.Done:
		return "done"
	default:
		if s.Reason != "" {
			return nameOf(s.Reason)
		}
		return string(s.Kind)
	}
}
