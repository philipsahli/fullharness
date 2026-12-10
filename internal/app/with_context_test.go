package app_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/philipsahli/fullharness/internal/app"
)

// "with context" on Start as new Session (#577): the old Session runs one
// turn with a fixed prompt, and the new Session's first prompt begins with
// the note the old Session's Agent wrote, then the user's message.

// withContextBody is the click on Start as new Session with "with context"
// ticked.
func withContextBody(refused string) map[string]any {
	return map[string]any{"id": refused, "action": "start-new-session", "withContext": true}
}

// startWithContext clicks Start as new Session with "with context" ticked
// and returns the new Session's summary.
func (f *fh) startWithContext(c *http.Client, id, refused string) map[string]any {
	f.t.Helper()
	status, body := f.post(c, "/api/sessions/"+id+"/refused", withContextBody(refused))
	if status != http.StatusCreated || body["id"] == nil {
		f.t.Fatalf("start with context: status %d (%v), want 201 with the new Session", status, body)
	}
	return body
}

// click is the answer to a request sent by clickWithContext.
type click struct {
	status int
	body   map[string]any
	err    error
}

// clickWithContext sends the click of startWithContext without waiting for
// its answer, which comes once the note turn has ended.
func (f *fh) clickWithContext(c *http.Client, id, refused string) <-chan click {
	f.t.Helper()
	b, err := json.Marshal(withContextBody(refused))
	if err != nil {
		f.t.Fatal(err)
	}
	req, err := http.NewRequest("POST", f.origin()+"/api/sessions/"+id+"/refused", bytes.NewReader(b))
	if err != nil {
		f.t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Origin", f.origin())
	out := make(chan click, 1)
	go func() {
		resp, err := c.Do(req)
		if err != nil {
			out <- click{err: err}
			return
		}
		defer func() { _ = resp.Body.Close() }() // the body was read
		var body map[string]any
		_ = json.NewDecoder(resp.Body).Decode(&body) // an empty body leaves it nil
		out <- click{status: resp.StatusCode, body: body}
	}()
	return out
}

// fhPrompts are the texts of the conversation's prompts that fh sent.
func fhPrompts(items []map[string]any) []string {
	var out []string
	for _, it := range items {
		if it["type"] == "user" && it["from"] == "fh" {
			out = append(out, it["text"].(string))
		}
	}
	return out
}

// notices are the texts of the conversation's notices.
func notices(items []map[string]any) []string {
	var out []string
	for _, it := range items {
		if it["type"] == "notice" {
			out = append(out, it["text"].(string))
		}
	}
	return out
}

func TestWithContextTheNewSessionsFirstPromptBeginsWithTheNote(t *testing.T) {
	t.Parallel()
	f, calls := startFhChecking(t, script{
		"prompts": map[string]any{app.HandoffNotePrompt: []any{map[string]any{"say": "The README uses British spelling."}}},
		"default": []any{map[string]any{"say": "ok"}},
	}, "scope_check = true")
	c, tab, id := idleWithPurpose(t, f)
	text := "[out] fix the billing page"
	refused := f.refuse(c, id, text)

	s := f.startWithContext(c, id, refused)
	newID := s["id"].(string)
	if title, _ := s["title"].(string); !strings.Contains(title, "billing") {
		t.Errorf("new Session's branch %q, want it named after the message, not the note", title)
	}
	waitTurn(t, tab, newID)
	want := "The README uses British spelling.\n\n" + text
	if got := userTexts(f.transcript(c, newID)); !slices.Equal(got, []string{want}) {
		t.Errorf("new Session's user turns %q, want the note, then the message", got)
	}
	if got := notices(f.transcript(c, newID)); len(got) != 0 {
		t.Errorf("new Session's notices %q, want none", got)
	}
	old := f.transcript(c, id)
	if got := userTexts(old); !slices.Equal(got, []string{app.HandoffNotePrompt}) {
		t.Errorf("old Session's user turns %q, want only the note prompt", got)
	}
	if got := fhPrompts(old); !slices.Equal(got, []string{app.HandoffNotePrompt}) {
		t.Errorf("old Session's prompts sent by fh %q, want the note prompt", got)
	}
	if n := countLines(t, calls); n != 1 {
		t.Errorf("%d Scope check calls, want 1: the note prompt is not checked", n)
	}
	if r := refusedOf(t, f, c, id); r != nil {
		t.Errorf("old Session's refused = %v, want none", r)
	}
	if recs := scopeRecords(t, f.opts.Dir); len(recs) != 1 || recs[0]["button"] != "start-new-session" {
		t.Errorf("records %v, want the check with button start-new-session", recs)
	}
}

func TestWithContextWaitsForTheRunningTurnAndHoldsTheButtons(t *testing.T) {
	t.Parallel()
	gate, openGate := turnGate(t)
	t.Cleanup(openGate)
	f, _ := startFhChecking(t, script{"prompts": map[string]any{
		"long":                []any{map[string]any{"waitFile": gate}, map[string]any{"say": "first"}},
		app.HandoffNotePrompt: []any{map[string]any{"say": "the note"}},
	}, "default": []any{map[string]any{"say": "ok"}}}, "scope_check = true")
	c, tab, id := idleWithPurpose(t, f)
	f.prompt(c, id, "long")
	waitState(t, tab, id, "working")
	refused := f.refuse(c, id, "[out] fix the billing page")

	answer := f.clickWithContext(c, id, refused)
	waitFor(t, tab, id, "the refused message waiting for the note", func(s map[string]any) bool {
		r, _ := s["refused"].(map[string]any)
		return r != nil && r["writingNote"] == true
	})
	for _, action := range []string{"start-new-session", "do-it-here", "dismiss"} {
		if status, body := f.refusedAction(c, id, refused, action); status != http.StatusConflict {
			t.Errorf("%s while fh waits for the note: status %d (%v), want 409", action, status, body)
		}
	}
	if got := userTexts(f.transcript(c, id)); !slices.Equal(got, []string{"long"}) {
		t.Errorf("user turns %q while the first turn runs, want only it", got)
	}

	openGate()
	var got click
	select {
	case got = <-answer:
	case <-time.After(waitBudget):
		t.Fatal("no answer to the click once the turn ended")
	}
	if got.err != nil || got.status != http.StatusCreated {
		t.Fatalf("start with context: status %d (%v, %v), want 201", got.status, got.body, got.err)
	}
	if turns := userTexts(f.transcript(c, id)); !slices.Equal(turns, []string{"long", app.HandoffNotePrompt}) {
		t.Errorf("old Session's user turns %q, want the note prompt after the running turn", turns)
	}
	newID := got.body["id"].(string)
	waitTurn(t, tab, newID)
	if turns := userTexts(f.transcript(c, newID)); !slices.Equal(turns, []string{"the note\n\n[out] fix the billing page"}) {
		t.Errorf("new Session's user turns %q, want the note, then the message", turns)
	}
}

// #577: a second message held back while fh writes the first one's note
// does not replace it, which would hide the wait and lose track of the
// second text. It is refused with 409, so the tab keeps it in the composer.
func TestASecondRefusalWhileTheNoteIsWrittenStaysInTheComposer(t *testing.T) {
	t.Parallel()
	gate, openGate := turnGate(t)
	t.Cleanup(openGate)
	f, _ := startFhChecking(t, script{"prompts": map[string]any{
		"long":                []any{map[string]any{"waitFile": gate}, map[string]any{"say": "first"}},
		app.HandoffNotePrompt: []any{map[string]any{"say": "the note"}},
	}, "default": []any{map[string]any{"say": "ok"}}}, "scope_check = true")
	c, tab, id := idleWithPurpose(t, f)
	f.prompt(c, id, "long")
	waitState(t, tab, id, "working")
	first := f.refuse(c, id, "[out] fix the billing page")
	answer := f.clickWithContext(c, id, first)
	waitFor(t, tab, id, "the refused message waiting for the note", func(s map[string]any) bool {
		r, _ := s["refused"].(map[string]any)
		return r != nil && r["writingNote"] == true
	})

	status, body := f.prompt(c, id, "[out] and the billing page's footer")
	if status != http.StatusConflict || !strings.Contains(fmt.Sprint(body["error"]), "handoff note") {
		t.Errorf("second out message while the note is written: status %d (%v), want 409 naming the note", status, body)
	}
	s := summaryOf(t, f, c, id)
	if r, _ := s["refused"].(map[string]any); r == nil || r["id"] != first || r["writingNote"] != true {
		t.Errorf("refused = %v, want the first, still waiting for its note", s["refused"])
	}
	if s["unsent"] != nil {
		t.Errorf("unsent = %v, want none: the tab kept the text", s["unsent"])
	}

	openGate()
	var got click
	select {
	case got = <-answer:
	case <-time.After(waitBudget):
		t.Fatal("no answer to the click once the turn ended")
	}
	if got.err != nil || got.status != http.StatusCreated {
		t.Fatalf("start with context: status %d (%v, %v), want 201", got.status, got.body, got.err)
	}
	if r := refusedOf(t, f, c, id); r != nil {
		t.Errorf("old Session's refused = %v after the start, want none", r)
	}
	if turns := userTexts(f.transcript(c, id)); !slices.Equal(turns, []string{"long", app.HandoffNotePrompt}) {
		t.Errorf("old Session's user turns %q, want no second message", turns)
	}
}

func TestWithoutANoteTheNewSessionStartsWithTheMessageAlone(t *testing.T) {
	t.Parallel()
	for name, steps := range map[string][]any{
		"the note turn fails":        {map[string]any{"fail": "overloaded"}},
		"the note turn is cancelled": {map[string]any{"say": "half a note"}, map[string]any{"stop": "cancelled"}},
		"the note turn has no text":  {},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f, _ := startFhChecking(t, script{
				"prompts": map[string]any{app.HandoffNotePrompt: steps},
				"default": []any{map[string]any{"say": "ok"}},
			}, "scope_check = true")
			c, tab, id := idleWithPurpose(t, f)
			text := "[out] fix the billing page"
			refused := f.refuse(c, id, text)

			newID := f.startWithContext(c, id, refused)["id"].(string)
			waitTurn(t, tab, newID)
			items := f.transcript(c, newID)
			if got := userTexts(items); !slices.Equal(got, []string{text}) {
				t.Errorf("new Session's user turns %q, want the message alone", got)
			}
			if got := notices(items); len(got) != 1 || !strings.Contains(got[0], "No handoff note") {
				t.Errorf("new Session's notices %q, want one that says the note is missing", got)
			}
			if r := refusedOf(t, f, c, id); r != nil {
				t.Errorf("old Session's refused = %v, want none", r)
			}
		})
	}
}
