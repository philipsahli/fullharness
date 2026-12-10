package session

import (
	"bytes"
	"errors"
	"slices"
	"testing"
)

type failingWriter struct{}

func (failingWriter) Write([]byte) (int, error) { return 0, errors.New("disk full") }

func TestAFailedLogWriteDoesNotStopTheStderrCopy(t *testing.T) {
	var cwds []string
	w := &cwdWriter{w: failingWriter{}, cwd: func(c string) { cwds = append(cwds, c) }}
	line := `Unexpected case: {"subtype":"vcs_state_changed","cwd":"/r/a"}` + "\n"
	if n, err := w.Write([]byte(line)); n != len(line) || err != nil {
		t.Errorf("Write = %d, %v; want %d, nil so io.Copy goes on", n, err, len(line))
	}
	if !slices.Equal(cwds, []string{"/r/a"}) {
		t.Errorf("cwds %v, want the event read anyway", cwds)
	}
}

func TestTheStderrCopyReadsVCSEventsSplitAcrossWritesAndKeepsEveryByte(t *testing.T) {
	var log bytes.Buffer
	var cwds []string
	w := &cwdWriter{w: &log, cwd: func(c string) { cwds = append(cwds, c) }}
	in := "[session/create] phase=settings\n" +
		`Unexpected case: {"type":"system","subtype":"vcs_state_changed","kind":"push","cwd":"/r/a"}` + "\n" +
		`Unexpected case: {"type":"system","subtype":"other","cwd":"/r/b"}` + "\n" + // not a vcs event
		`a "vcs_state_changed" line with no JSON` + "\n" +
		`Unexpected case: {"type":"system","subtype":"vcs_state_changed","kind":"merge","cwd":"/r/c"}` + "\n"
	// A pipe read can end anywhere in a line.
	for i := 0; i < len(in); i += 7 {
		if _, err := w.Write([]byte(in[i:min(i+7, len(in))])); err != nil {
			t.Fatal(err)
		}
	}
	if log.String() != in {
		t.Errorf("the log got %q, want every byte the Agent wrote", log.String())
	}
	if want := []string{"/r/a", "/r/c"}; !slices.Equal(cwds, want) {
		t.Errorf("cwds %v, want %v", cwds, want)
	}
}

func TestAMoveIsTwoEventsInARowFromTheSameOtherWorktree(t *testing.T) {
	resolve := func(cwd string) string {
		return map[string]string{"/w/a": "/w/a", "/w/a/web": "/w/a", "/w/b": "/w/b", "/w/own": "/w/own"}[cwd]
	}
	for _, tc := range []struct {
		name   string
		events []string
		want   string // the Worktree the last event adopts
	}{
		{"one event", []string{"/w/a"}, ""},
		{"two in a row, one from a folder inside", []string{"/w/a", "/w/a/web"}, "/w/a"},
		{"another Worktree between", []string{"/w/a", "/w/b", "/w/a"}, ""},
		{"its own Worktree between", []string{"/w/a", "/w/own", "/w/a"}, ""},
		{"outside the Project between", []string{"/w/a", "/elsewhere", "/w/a"}, ""},
		{"its own Worktree twice", []string{"/w/own", "/w/own"}, ""},
	} {
		var m moves
		got := ""
		for _, e := range tc.events {
			got = m.seen(e, "/w/own", resolve)
		}
		if got != tc.want {
			t.Errorf("%s: adopts %q, want %q", tc.name, got, tc.want)
		}
	}
}
