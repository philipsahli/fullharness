package app_test

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/philipsahli/fullharness/internal/app"
)

// stateAfterASession runs a Session to its end, stops fh and returns fh, the
// state file's path and its top-level fields.
func stateAfterASession(t *testing.T) (f *fh, file string, fields map[string]json.RawMessage) {
	t.Helper()
	f = startFhWithAgent(t, script{})
	c := f.authorisedClient()
	repo := realPath(t, newRepo(t, t.TempDir(), "shop"))
	f.addProject(c, repo)
	tab := f.connectTab(c)
	id := f.startSession(c, map[string]any{"project": repo, "worktree": repo, "agent": "claude"})
	waitState(t, tab, id, "idle")
	f.stop()
	file = filepath.Join(f.opts.Dir, "state.json")
	return f, file, stateFields(t, file)
}

func stateFields(t *testing.T, file string) map[string]json.RawMessage {
	t.Helper()
	b, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(b, &fields); err != nil {
		t.Fatal(err)
	}
	return fields
}

func schemaVersion(t *testing.T, fields map[string]json.RawMessage) int {
	t.Helper()
	raw, ok := fields["schema_version"]
	if !ok {
		t.Fatalf("state.json has no schema_version; its fields: %v", fields)
	}
	var v int
	if err := json.Unmarshal(raw, &v); err != nil {
		t.Fatal(err)
	}
	return v
}

func writeStateFields(t *testing.T, file string, fields map[string]json.RawMessage) string {
	t.Helper()
	b, err := json.Marshal(fields)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, b, 0o600); err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestFhRefusesAStateFileFromANewerFhAndLeavesItAsItIs(t *testing.T) {
	t.Parallel()
	f, file, fields := stateAfterASession(t)
	current := schemaVersion(t, fields)
	// sessions in a shape this fh can't read: the refusal has to come from
	// the number, before the rest is read.
	fields["schema_version"] = json.RawMessage(fmt.Sprint(current + 1))
	fields["sessions"] = json.RawMessage(`"a newer shape"`)
	newer := writeStateFields(t, file, fields)

	inst, err := app.Start(context.Background(), f.opts)
	if err == nil {
		stopFh(t, inst)
		t.Fatal("fh started on a state file from a newer fh")
	}

	for _, want := range []string{
		fmt.Sprintf("schema version %d", current+1),
		fmt.Sprintf("up to version %d", current),
		"newer fh",
		file,
	} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error %q does not say %q", err, want)
		}
	}
	after, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	if string(after) != newer {
		t.Errorf("state.json changed:\n got %s\nwant %s", after, newer)
	}
	// No launch file is left, or the next fh would hand off to nothing.
	if _, err := os.Stat(filepath.Join(f.opts.Dir, "launch.json")); !os.IsNotExist(err) {
		t.Errorf("launch.json after the refusal: %v, want none", err)
	}
}

func TestAStateFileWithNoSchemaVersionLoadsAndGetsOneOnTheNextSave(t *testing.T) {
	t.Parallel()
	f, file, fields := stateAfterASession(t)
	current := schemaVersion(t, fields)
	delete(fields, "schema_version") // as an fh from before #383 wrote it
	writeStateFields(t, file, fields)

	restarted := startFhWith(t, f.opts)
	c := restarted.authorisedClient()
	if sessions := objects(t, restarted.state(c), "sessions"); len(sessions) != 1 || sessions[0]["state"] != "exited" {
		t.Fatalf("sessions from the old file = %v, want the one Session, Exited", sessions)
	}
	// Closing the Session is a save.
	id := objects(t, restarted.state(c), "sessions")[0]["id"].(string)
	if status, body := restarted.post(c, "/api/sessions/"+id+"/close", nil); status >= 300 {
		t.Fatalf("close: status %d (%v)", status, body)
	}
	restarted.stop()

	if got := schemaVersion(t, stateFields(t, file)); got != current {
		t.Errorf("schema_version after a save = %d, want %d", got, current)
	}
}

func TestAStateFileOfThisSchemaVersionLoads(t *testing.T) {
	t.Parallel()
	f, _, fields := stateAfterASession(t)
	schemaVersion(t, fields) // the file has the number

	restarted := startFhWith(t, f.opts)
	if sessions := objects(t, restarted.state(restarted.authorisedClient()), "sessions"); len(sessions) != 1 {
		t.Errorf("sessions after a restart = %v, want the one Session", sessions)
	}
}
