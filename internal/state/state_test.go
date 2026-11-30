package state

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeState(t *testing.T, content string) (dir, file string) {
	t.Helper()
	dir = t.TempDir()
	file = filepath.Join(dir, fileName)
	if err := os.WriteFile(file, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return dir, file
}

func savedVersion(t *testing.T, file string) (version int, has bool) {
	t.Helper()
	b, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(b, &fields); err != nil {
		t.Fatal(err)
	}
	raw, has := fields["schema_version"]
	if !has {
		return 0, false
	}
	if err := json.Unmarshal(raw, &version); err != nil {
		t.Fatal(err)
	}
	return version, true
}

func TestAStateFileFromANewerFhIsRefusedAndLeftAsItIs(t *testing.T) {
	// sessions is a string here, which this fh's types can't hold: the
	// refusal must come from the number, before the rest is read.
	newer := fmt.Sprintf(`{"schema_version": %d, "createdWorktrees": ["/w/a"], "sessions": "new shape", "fromTheFuture": true}`, schemaVersion+1)
	dir, file := writeState(t, newer)

	_, err := Open(dir)
	if err == nil {
		t.Fatal("Open read a state file from a newer fh")
	}
	for _, want := range []string{
		fmt.Sprintf("schema version %d", schemaVersion+1),
		fmt.Sprintf("up to version %d", schemaVersion),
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
		t.Errorf("state file changed:\n got %s\nwant %s", after, newer)
	}
}

func TestAStateFileWithNoSchemaVersionLoadsAndGetsOneOnTheNextSave(t *testing.T) {
	dir, file := writeState(t, `{"createdWorktrees": ["/w/a"], "agentCommands": {"claude": ["review"]}}`)

	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	if !s.CreatedWorktree("/w/a") {
		t.Error("the Worktree in the old file is not known after Open")
	}
	if names, ok := s.Commands("claude"); !ok || len(names) != 1 || names[0] != "review" {
		t.Errorf("Commands(claude) = %v, %v; want [review], true", names, ok)
	}
	if _, has := savedVersion(t, file); has {
		t.Fatal("Open wrote the file; it should change on the next save only")
	}

	if err := s.AddWorktree("/w/b"); err != nil {
		t.Fatal(err)
	}
	if v, has := savedVersion(t, file); !has || v != schemaVersion {
		t.Errorf("schema_version after a save = %d (present: %v), want %d", v, has, schemaVersion)
	}
	again, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	if !again.CreatedWorktree("/w/a") || !again.CreatedWorktree("/w/b") {
		t.Error("a Worktree was lost in the upgrade")
	}
}

func TestAStateFileOfThisSchemaVersionLoads(t *testing.T) {
	dir, _ := writeState(t, fmt.Sprintf(`{"schema_version": %d, "createdWorktrees": ["/w/a"]}`, schemaVersion))

	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	if !s.CreatedWorktree("/w/a") {
		t.Error("the Worktree in the file is not known after Open")
	}
}

func TestANewStateFileHasTheSchemaVersion(t *testing.T) {
	dir := t.TempDir()
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.AddWorktree("/w/a"); err != nil {
		t.Fatal(err)
	}
	if v, has := savedVersion(t, filepath.Join(dir, fileName)); !has || v != schemaVersion {
		t.Errorf("schema_version = %d (present: %v), want %d", v, has, schemaVersion)
	}
}
