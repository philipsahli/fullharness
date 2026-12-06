package app_test

import (
	"net/http"
	"os"
	"slices"
	"strings"
	"testing"
)

// A reply to the Agent's question (#579): the Scope check gets the last text
// the Agent wrote in its last turn as context, so the classifier can read a
// reply such as "the second one" as in.

// inputEnd ends each input scopeArm appends to calls.in.
const inputEnd = "<<<end of input>>>"

// scopeInputs is what the fake classifier read on stdin for each Scope
// check, oldest first.
func scopeInputs(t *testing.T, calls string) []string {
	t.Helper()
	data, err := os.ReadFile(calls + ".in")
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		t.Fatal(err)
	}
	parts := strings.Split(string(data), inputEnd+"\n")
	return parts[:len(parts)-1]
}

// lastAgentPart is the part of a Scope check's input that holds the Agent's
// last message.
func lastAgentPart(input string) string {
	_, after, _ := strings.Cut(input, "The agent's last message:\n")
	part, _, _ := strings.Cut(after, "\n\nThe user's new message:")
	return part
}

func TestAReplyToTheAgentsQuestionIsCheckedWithTheQuestionAndDelivered(t *testing.T) {
	t.Parallel()
	f, calls := startFhChecking(t, script{"prompts": map[string]any{
		"tidy the intro": []any{map[string]any{"say": "The intro is shorter now."}},
		"and the badges": []any{
			map[string]any{"say": "I read the README."},
			map[string]any{"tool": map[string]any{"id": "t1", "title": "Read README.md", "kind": "read", "status": "completed", "text": "TOOL OUTPUT: badge lines"}},
			map[string]any{"say": "Which badge first, build or coverage?"},
		},
	}, "default": []any{map[string]any{"say": "ok"}}}, "scope_check = true")
	c, tab, id := idleWithPurpose(t, f)
	for _, text := range []string{"tidy the intro", "and the badges"} {
		f.prompt(c, id, text)
		waitTurn(t, tab, id)
	}

	if status, body := f.prompt(c, id, "the second one"); status != http.StatusAccepted {
		t.Fatalf("reply: status %d (%v), want 202", status, body)
	}
	waitTurn(t, tab, id)

	if got := userTexts(f.transcript(c, id)); !slices.Equal(got, []string{"tidy the intro", "and the badges", "the second one"}) {
		t.Errorf("user turns %q, want the reply delivered", got)
	}
	in := scopeInputs(t, calls)
	if len(in) != 3 {
		t.Fatalf("%d Scope check inputs, want 3", len(in))
	}
	if got := lastAgentPart(in[0]); got != "(none)" {
		t.Errorf("the first check, with no Agent message yet, read %q as context, want (none)", got)
	}
	if got := lastAgentPart(in[2]); got != "Which badge first, build or coverage?" {
		t.Errorf("the reply's check read %q as context, want only the Agent's question: no tool output, no earlier text", got)
	}
}

func TestAMessageThatIgnoresTheAgentsQuestionIsStillRefused(t *testing.T) {
	t.Parallel()
	f, calls := startFhChecking(t, script{"default": []any{map[string]any{"say": "Which badge first, build or coverage?"}}}, "scope_check = true")
	c, tab, id := idleWithPurpose(t, f)
	f.prompt(c, id, "tidy the intro")
	waitTurn(t, tab, id)

	f.refuse(c, id, "[out] fix the billing page")

	if got := userTexts(f.transcript(c, id)); !slices.Equal(got, []string{"tidy the intro"}) {
		t.Errorf("user turns %q, want the refused message not delivered", got)
	}
	if in := scopeInputs(t, calls); len(in) != 2 || lastAgentPart(in[1]) != "Which badge first, build or coverage?" {
		t.Errorf("Scope check inputs %q, want the second with the Agent's question", in)
	}
}

func TestALastTurnWithoutTextGivesNoContext(t *testing.T) {
	t.Parallel()
	f, calls := startFhChecking(t, script{"prompts": map[string]any{
		"tidy the intro": []any{map[string]any{"say": "Build or coverage badge?"}},
		"build":          []any{map[string]any{"tool": map[string]any{"id": "t1", "title": "Edit README.md", "kind": "edit", "status": "completed", "text": "TOOL OUTPUT"}}},
	}, "default": []any{map[string]any{"say": "ok"}}}, "scope_check = true")
	c, tab, id := idleWithPurpose(t, f)
	for _, text := range []string{"tidy the intro", "build", "now the footer"} {
		f.prompt(c, id, text)
		waitTurn(t, tab, id)
	}

	in := scopeInputs(t, calls)
	if len(in) != 3 {
		t.Fatalf("%d Scope check inputs, want 3", len(in))
	}
	if got := lastAgentPart(in[2]); got != "(none)" {
		t.Errorf("after a turn without text the check read %q as context, want (none): the question was already answered", got)
	}
}

// restartAndReopen stops f, starts fh again on its folder and reopens
// Session id.
func restartAndReopen(t *testing.T, f *fh, id string) (*fh, *http.Client) {
	t.Helper()
	f.stop()
	f = startFhWith(t, f.opts)
	c := f.authorisedClient()
	tab := f.connectTab(c)
	if status, body := f.post(c, "/api/sessions/"+id+"/reopen", nil); status != http.StatusAccepted {
		t.Fatalf("reopen: status %d (%v), want 202", status, body)
	}
	waitState(t, tab, id, "idle")
	return f, c
}

func TestAfterARestartTheCheckGetsTheLastAgentMessageFhStillHas(t *testing.T) {
	t.Parallel()
	t.Run("the Agent replays the conversation", func(t *testing.T) {
		t.Parallel()
		f, calls := startFhChecking(t, script{
			"history": []any{map[string]any{"user": "tidy the intro"}, map[string]any{"agent": "Postgres or SQLite for the example?"}},
			"default": []any{map[string]any{"say": "ok"}},
		}, "scope_check = true")
		_, _, id := idleWithPurpose(t, f)
		f, c := restartAndReopen(t, f, id)

		if status, body := f.prompt(c, id, "use Postgres"); status != http.StatusAccepted {
			t.Fatalf("reply: status %d (%v), want 202", status, body)
		}
		if in := scopeInputs(t, calls); len(in) != 1 || lastAgentPart(in[0]) != "Postgres or SQLite for the example?" {
			t.Errorf("Scope check inputs %q, want one with the replayed question", in)
		}
	})
	t.Run("fh no longer has the message", func(t *testing.T) {
		t.Parallel()
		f, calls := startFhChecking(t, script{"default": []any{map[string]any{"say": "Postgres or SQLite for the example?"}}}, "scope_check = true")
		c, tab, id := idleWithPurpose(t, f)
		f.prompt(c, id, "tidy the intro")
		waitTurn(t, tab, id)
		f, c = restartAndReopen(t, f, id)

		if status, body := f.prompt(c, id, "use Postgres"); status != http.StatusAccepted {
			t.Fatalf("reply: status %d (%v), want 202", status, body)
		}
		if in := scopeInputs(t, calls); len(in) != 2 || lastAgentPart(in[1]) != "(none)" {
			t.Errorf("Scope check inputs %q, want the second without context", in)
		}
	})
}
