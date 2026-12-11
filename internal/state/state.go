// Package state keeps fh's runtime-state file, state.json: facts fh needs
// across restarts that aren't the user's configuration: the Worktrees fh
// created (#4), Sessions (#9) with their Ideas and Spec links (#14), and
// each Agent's slash commands (#13).
package state

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"sync"

	"github.com/philipsahli/fullharness/internal/fileutil"
)

const fileName = "state.json"

// schemaVersion is the shape of state.json this fh writes. Raise it when an
// older fh would misread the file or lose data by saving it: a field that
// changes type or meaning, or a new field whose loss breaks something. A new
// field an older fh can drop without harm doesn't need a new number. An fh
// that meets a higher number refuses to start (#383); before that, it
// dropped the fields it didn't know on its next save.
//
// 2 (#390): skippedVersion. An fh that writes 1 would drop it, and the user
// would get the Update notice they skipped again.
const schemaVersion = 2

// Store is state.json. It is safe for concurrent use.
type Store struct {
	file string

	mu   sync.Mutex
	data data
}

type data struct {
	// SchemaVersion is schemaVersion as of the fh that saved the file. A
	// file from before #383 has none; it loads, and gets the number on the
	// next save.
	SchemaVersion int `json:"schema_version"`
	// CreatedWorktrees are the Worktree paths fh created. Every other
	// non-main Worktree is an Agent worktree.
	CreatedWorktrees []string `json:"createdWorktrees"`
	// Sessions is what fh keeps of each Session across restarts (#9); the
	// session package owns its shape.
	Sessions json.RawMessage `json:"sessions,omitempty"`
	// AgentCommands are each Agent's slash command names, as its latest
	// Session reported them, so skill buttons know them after a restart.
	AgentCommands map[string][]string `json:"agentCommands,omitempty"`
	// Autopilot is Autopilot's record of the steps it took (ADR-0009); the
	// autopilot package owns its shape.
	Autopilot json.RawMessage `json:"autopilot,omitempty"`
	// SkippedVersion is the release tag the user picked "Skip this version"
	// for in the Update notice (#390). fh shows no notice for it again; a
	// newer release gets one.
	SkippedVersion string `json:"skippedVersion,omitempty"`
	// Waits are when each open wait for the user began (#710), so "waited
	// 3h" stays right across a restart; internal/app owns its shape. A
	// file without it loads with no starts: each wait begins at the first
	// look after the start. An older fh drops it on save, which costs only
	// those starts, so it needs no new schemaVersion.
	Waits json.RawMessage `json:"waits,omitempty"`
}

// Open reads state.json from dir; a missing file is an empty state. A file
// a newer fh wrote is an error, and stays as it is.
func Open(dir string) (*Store, error) {
	s := &Store{file: filepath.Join(dir, fileName)}
	b, err := os.ReadFile(s.file)
	if errors.Is(err, fs.ErrNotExist) {
		return s, nil
	}
	if err != nil {
		return nil, err
	}
	// The number is read on its own first: the rest of a newer file may not
	// fit this fh's types.
	var head struct {
		SchemaVersion int `json:"schema_version"`
	}
	if err := json.Unmarshal(b, &head); err != nil {
		return nil, fmt.Errorf("read %s: %w", s.file, err)
	}
	if head.SchemaVersion > schemaVersion {
		return nil, fmt.Errorf("%s has schema version %d, and this fh reads up to version %d: a newer fh wrote the file. Update fh, or start it with --dir on another folder",
			s.file, head.SchemaVersion, schemaVersion)
	}
	if err := json.Unmarshal(b, &s.data); err != nil {
		return nil, fmt.Errorf("read %s: %w", s.file, err)
	}
	return s, nil
}

// AddWorktree records that fh created the Worktree at path.
func (s *Store) AddWorktree(path string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if slices.Contains(s.data.CreatedWorktrees, path) {
		return nil
	}
	s.data.CreatedWorktrees = append(s.data.CreatedWorktrees, path)
	return s.save()
}

// save writes state.json; the caller holds s.mu.
func (s *Store) save() error {
	s.data.SchemaVersion = schemaVersion
	b, err := json.MarshalIndent(s.data, "", "  ")
	if err != nil {
		return err
	}
	return fileutil.WriteAtomic(s.file, b)
}

// RemoveWorktree forgets path, after creating it failed or after the user
// removed it.
func (s *Store) RemoveWorktree(path string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.data.CreatedWorktrees = slices.DeleteFunc(s.data.CreatedWorktrees, func(p string) bool { return p == path })
	return s.save()
}

// SetSessions replaces the saved Sessions with v, as JSON.
func (s *Store) SetSessions(v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.data.Sessions = b
	return s.save()
}

// Sessions decodes the saved Sessions into v; nothing saved leaves v as is.
func (s *Store) Sessions(v any) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.data.Sessions) == 0 {
		return nil
	}
	return json.Unmarshal(s.data.Sessions, v)
}

// SetAutopilot replaces Autopilot's record with v, as JSON.
func (s *Store) SetAutopilot(v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.data.Autopilot = b
	return s.save()
}

// Autopilot decodes Autopilot's record into v; nothing saved leaves v as is.
func (s *Store) Autopilot(v any) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.data.Autopilot) == 0 {
		return nil
	}
	return json.Unmarshal(s.data.Autopilot, v)
}

// SetWaits replaces the saved wait starts with v, as JSON.
func (s *Store) SetWaits(v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.data.Waits = b
	return s.save()
}

// Waits decodes the saved wait starts into v; nothing saved leaves v as is.
func (s *Store) Waits(v any) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.data.Waits) == 0 {
		return nil
	}
	return json.Unmarshal(s.data.Waits, v)
}

// CreatedWorktree reports whether fh created the Worktree at path.
func (s *Store) CreatedWorktree(path string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Contains(s.data.CreatedWorktrees, path)
}

// SetCommands records agentID's slash command names; an unchanged list is
// not written again.
func (s *Store) SetCommands(agentID string, names []string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if old, ok := s.data.AgentCommands[agentID]; ok && slices.Equal(old, names) {
		return nil
	}
	if s.data.AgentCommands == nil {
		s.data.AgentCommands = map[string][]string{}
	}
	s.data.AgentCommands[agentID] = slices.Clone(names)
	return s.save()
}

// Commands returns agentID's recorded slash command names; ok is false when
// none of its Sessions has reported them yet.
func (s *Store) Commands(agentID string) (names []string, ok bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	names, ok = s.data.AgentCommands[agentID]
	return slices.Clone(names), ok
}

// SetSkippedVersion records the release the user skipped in the Update
// notice. One version is kept: a later skip replaces it, because fh only
// ever offers the newest release.
func (s *Store) SetSkippedVersion(tag string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.data.SkippedVersion = tag
	return s.save()
}

// SkippedVersion returns the release the user skipped, "" when none.
func (s *Store) SkippedVersion() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.data.SkippedVersion
}
