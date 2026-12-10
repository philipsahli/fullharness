package classify

import (
	"bufio"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"time"
)

// setFile is the replay set. It sits next to state.json rather than in it:
// it grows with every unclear turn end, and holds Agent messages from the
// user's repos, which go nowhere but to the configured Provider (ADR-0010).
const setFile = "classifier.jsonl"

// call is one Provider call. Override is filled in from later override
// lines when the log is read.
type call struct {
	ID string `json:"id"`
	// Kind is the Kind's name. Records from before #569 have none; read
	// makes them turn-end records, the only kind there was.
	Kind         string    `json:"kind"`
	Time         time.Time `json:"time"`
	Session      string    `json:"session,omitempty"`
	Provider     string    `json:"provider"`
	Message      string    `json:"message"`
	Answer       string    `json:"answer"`
	Verdict      Verdict   `json:"verdict"`
	Error        string    `json:"error,omitempty"`
	LatencyMS    int64     `json:"latencyMs"`
	InputTokens  int       `json:"inputTokens,omitempty"`
	OutputTokens int       `json:"outputTokens,omitempty"`
	CostUSD      float64   `json:"costUsd,omitempty"`
	Override     Verdict   `json:"-"`
	// Button is what the user did with the call's result, from a later
	// button line: for a Scope check that held a message back, the button
	// they clicked on the refused message (#574).
	Button string `json:"-"`
}

// want is the right verdict as far as fh knows: the user's override, else
// the recorded one.
func (c call) want() Verdict {
	if c.Override != "" {
		return c.Override
	}
	return c.Verdict
}

// lineKind says what a line of the log holds.
type lineKind string

const (
	callLine     lineKind = "call"
	overrideLine lineKind = "override"
	buttonLine   lineKind = "button"
)

// line is one line of the log: a call, or an override of an earlier one,
// or the button the user clicked on an earlier one's result. Appending
// these, not rewriting the call, keeps the file append-only.
type line struct {
	Kind      lineKind  `json:"kind"`
	Call      *call     `json:"call,omitempty"`
	Overrides string    `json:"overrides,omitempty"` // the call's ID, for an override
	Override  Verdict   `json:"override,omitempty"`
	Of        string    `json:"of,omitempty"` // the call's ID, for a button
	Button    string    `json:"button,omitempty"`
	At        time.Time `json:"at,omitzero"`
}

type replaySet struct {
	file string
	mu   sync.Mutex
}

func openReplaySet(dir string) (*replaySet, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	return &replaySet{file: filepath.Join(dir, setFile)}, nil
}

func (l *replaySet) addCall(c call) error {
	return l.append(line{Kind: callLine, Call: &c})
}

func (l *replaySet) addOverride(id string, v Verdict) error {
	calls, err := l.read()
	if err != nil {
		return err
	}
	found := false
	for _, c := range calls {
		// An override is a turn-end verdict, so only a turn-end call has one.
		found = found || (c.ID == id && c.Kind == TurnEnd.Name)
	}
	if !found {
		return ErrNoCall
	}
	return l.append(line{Kind: overrideLine, Overrides: id, Override: v, At: time.Now().UTC()})
}

func (l *replaySet) addButton(id, button string) error {
	calls, err := l.read()
	if err != nil {
		return err
	}
	if !slices.ContainsFunc(calls, func(c call) bool { return c.ID == id }) {
		return ErrNoCall
	}
	return l.append(line{Kind: buttonLine, Of: id, Button: button, At: time.Now().UTC()})
}

func (l *replaySet) append(ln line) error {
	b, err := json.Marshal(ln)
	if err != nil {
		return err
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	f, err := os.OpenFile(l.file, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	if _, err := f.Write(append(b, '\n')); err != nil {
		_ = f.Close() // the write error is the one to report
		return err
	}
	return f.Close()
}

// readKind returns the calls of one kind in order, each with its latest
// override.
func (l *replaySet) readKind(kind string) ([]call, error) {
	all, err := l.read()
	if err != nil {
		return nil, err
	}
	var calls []call
	for _, c := range all {
		if c.Kind == kind {
			calls = append(calls, c)
		}
	}
	return calls, nil
}

// read returns the calls of every kind in order, each with its latest
// override.
func (l *replaySet) read() ([]call, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	f, err := os.Open(l.file)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }() // read-only: a close error loses nothing

	var calls []call
	index := map[string]int{}
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 64*1024), 16*1024*1024) // Agent messages can be long
	for sc.Scan() {
		var ln line
		if err := json.Unmarshal(sc.Bytes(), &ln); err != nil {
			// A line cut short (fh stopped mid-write) costs one
			// measurement; the rest of the set still counts.
			continue
		}
		switch ln.Kind {
		case callLine:
			if ln.Call != nil {
				if ln.Call.Kind == "" {
					ln.Call.Kind = TurnEnd.Name
				}
				index[ln.Call.ID] = len(calls)
				calls = append(calls, *ln.Call)
			}
		case overrideLine:
			if i, ok := index[ln.Overrides]; ok {
				calls[i].Override = ln.Override
			}
		case buttonLine:
			if i, ok := index[ln.Of]; ok {
				calls[i].Button = ln.Button
			}
		}
	}
	return calls, sc.Err()
}
